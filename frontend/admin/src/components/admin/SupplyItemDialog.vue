<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { supplyAPI, type SupplyDelistResult, type SupplyItemDetail, type SupplyPublishResult, type SupplyRowError } from '@/api/supply'
import FileInput from '@/components/FileInput.vue'
import SupplyFieldInputs from '@/components/admin/SupplyFieldInputs.vue'
import SupplyReasonDialog from '@/components/admin/SupplyReasonDialog.vue'
import ViolationDialog from '@/components/admin/ViolationDialog.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { useAdminAuthStore } from '@/stores/auth'
import { confirmAction } from '@/utils/confirm'
import { formatDate, getLocalizedText } from '@/utils/format'
import { notifyError, notifySuccess } from '@/utils/notify'
import { formatCurrentLocaleSkuSpec } from '@/utils/sku'
import { changedValues, PROOF_ACCEPT, supplyItemStatusClass, supplyItemStatusKey, supplyReasonText } from '@/utils/supply'

const props = defineProps<{ itemId: number | null }>()
const emit = defineEmits<{ close: []; changed: [] }>()

const { t, locale } = useI18n()
const authStore = useAdminAuthStore()
const canReview = computed(() => authStore.hasPermission('POST:/admin/supply/items/:id/approve'))
const canMarkViolation = computed(() => authStore.hasPermission('POST:/admin/supply/items/:id/violation'))
const violating = ref(false)
const violationTarget = computed(() => (violating.value && item.value ? { scope: 'item' as const, id: item.value.id } : null))
const revokedViolations = computed(() => item.value?.violation_history.filter((entry) => entry.revoked_at) ?? [])
const canReveal = computed(() => authStore.hasPermission('POST:/admin/supply/items/:id/reveal'))
const canViewProof = computed(() => authStore.hasPermission('GET:/admin/supply/payment-proofs/:id'))

const item = ref<SupplyItemDetail | null>(null)
const revealed = ref<Record<string, string> | null>(null)
const proof = ref<{ url: string; isImage: boolean } | null>(null)
const checks = ref<string[]>([])
const priceConfirmed = ref(false)
const busy = ref(false)

const editing = ref(false)
const editValues = ref<Record<string, string>>({})
const editCleared = ref<string[]>([])
const editPrice = ref('')
const editProof = ref<File | null>(null)
const editErrors = ref<SupplyRowError[]>([])

const clearProof = () => {
  if (proof.value) URL.revokeObjectURL(proof.value.url)
  proof.value = null
}

const load = async (id: number) => {
  revealed.value = null
  checks.value = []
  priceConfirmed.value = false
  editing.value = false
  clearProof()
  try {
    item.value = (await supplyAPI.item(id)).data.data as SupplyItemDetail
  } catch {
    emit('close')
  }
}

watch(
  () => props.itemId,
  (id) => {
    item.value = null
    revealed.value = null
    clearProof()
    if (id) void load(id)
  },
  { immediate: true },
)
onBeforeUnmount(clearProof)

const productLabel = computed(() =>
  item.value
    ? [getLocalizedText(item.value.product_title), formatCurrentLocaleSkuSpec(item.value.sku_spec_values ?? undefined, locale.value)].filter(Boolean).join(' / ')
    : '',
)
const canApprove = computed(() => Boolean(item.value) && priceConfirmed.value && item.value!.required_checks.every((check) => checks.value.includes(check)))
const canEditSelf = computed(() => canReview.value && item.value?.is_self && item.value.status === 'pending')

const toggleCheck = (check: string, value: boolean | 'indeterminate') => {
  checks.value = value === true ? [...checks.value, check] : checks.value.filter((entry) => entry !== check)
}

const afterChange = async (message: string) => {
  notifySuccess(message)
  emit('changed')
  if (props.itemId) await load(props.itemId)
}

const reloadAfterViolation = () => {
  emit('changed')
  if (props.itemId) void load(props.itemId)
}

const approve = async () => {
  if (!item.value) return
  busy.value = true
  try {
    await supplyAPI.approveItem(item.value.id, { revision: item.value.revision, supply_price: item.value.supply_price, handover_checks: checks.value })
    await afterChange(t('admin.supply.review.approved'))
  } catch {
    // 请求层已提示错误；内容可能已被供应商修改，重新加载最新版本
    await load(item.value.id)
  } finally {
    busy.value = false
  }
}

type ReasonAction = 'reject' | 'delist' | 'dismiss' | 'reveal' | 'revokeViolation'
const reasonAction = ref<ReasonAction>('reject')
const reasonOpen = ref(false)
const askReason = (action: ReasonAction) => {
  reasonAction.value = action
  reasonOpen.value = true
}
const runReason = async (reason: string) => {
  const current = item.value!
  if (reasonAction.value === 'reveal') {
    revealed.value = (await supplyAPI.revealItem(current.id, reason)).data.data.values as Record<string, string>
    return
  }
  if (reasonAction.value === 'delist') {
    const result = (await supplyAPI.delistItem(current.id, reason)).data.data as SupplyDelistResult
    await afterChange(t(result.pending > 0 ? 'admin.supply.review.delistPending' : 'admin.supply.review.done'))
    return
  }
  const requests: Record<Exclude<ReasonAction, 'reveal' | 'delist'>, () => Promise<unknown>> = {
    revokeViolation: () => supplyAPI.revokeViolation(current.id, reason),
    reject: () => supplyAPI.rejectItem(current.id, { revision: current.revision, reason }),
    dismiss: () => supplyAPI.dismissDelistRequest(current.id, reason),
  }
  await requests[reasonAction.value]()
  await afterChange(t('admin.supply.review.done'))
}

const publish = async () => {
  if (!item.value) return
  busy.value = true
  try {
    const result = (await supplyAPI.publishItems([item.value.id])).data.data as SupplyPublishResult
    const failure = result.failures[0]
    if (failure) notifyError(failure.message)
    else await afterChange(t('admin.supply.items.published', { count: result.published }))
  } catch {
    // 请求层已提示错误
  } finally {
    busy.value = false
  }
}

const loadProof = async () => {
  if (!item.value) return
  const blob = (await supplyAPI.proof(item.value.payment_proof_id)).data as Blob
  clearProof()
  proof.value = { url: URL.createObjectURL(blob), isImage: blob.type.startsWith('image/') }
}

const startEdit = () => {
  editValues.value = {}
  editCleared.value = []
  editPrice.value = item.value!.supply_price
  editProof.value = null
  editErrors.value = []
  editing.value = true
}

const saveEdit = async () => {
  if (!item.value) return
  busy.value = true
  try {
    const proofId = editProof.value ? ((await supplyAPI.uploadSelfProof(editProof.value)).data.data.id as number) : 0
    const response = await supplyAPI.updateSelfItem(item.value.id, {
      revision: item.value.revision,
      values: changedValues(editValues.value, editCleared.value),
      supply_price: editPrice.value,
      payment_proof_id: proofId,
    })
    editErrors.value = response.data.data.errors as SupplyRowError[]
    if (editErrors.value.length === 0) await afterChange(t('admin.supply.review.done'))
  } catch {
    // 请求层已提示错误，保留已填内容
  } finally {
    busy.value = false
  }
}

const withdraw = async () => {
  const confirmed = await confirmAction({ description: t('admin.supply.review.withdrawConfirm'), variant: 'destructive' })
  if (!confirmed || !item.value) return
  await supplyAPI.withdrawSelfItem(item.value.id)
  await afterChange(t('admin.supply.review.done'))
}
</script>

<template>
  <Dialog :open="itemId !== null" @update:open="(value) => { if (!value) emit('close') }">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-3xl p-4 sm:p-6">
      <DialogHeader>
        <DialogTitle class="flex flex-wrap items-center gap-2">
          {{ t('admin.supply.item') }} #{{ itemId }}
          <span v-if="item" class="inline-flex rounded-full border px-2 py-0.5 text-xs font-normal" :class="supplyItemStatusClass(item)">
            {{ t(supplyItemStatusKey(item)) }}
          </span>
        </DialogTitle>
        <DialogDescription>
          <template v-if="item">{{ item.supplier_name }} · {{ t('admin.supply.batch') }} #{{ item.batch_id }} · {{ productLabel }}</template>
        </DialogDescription>
      </DialogHeader>

      <div v-if="item" class="space-y-6">
        <p v-if="item.status_reason" class="rounded-md border border-border bg-muted/30 px-3 py-2 text-sm">{{ t('admin.supply.reason') }}: {{ supplyReasonText(item.status_reason, t) }}</p>
        <p v-if="item.purged_at" class="rounded-md border border-border bg-muted/30 px-3 py-2 text-sm">{{ t('admin.supply.review.purged', { date: formatDate(item.purged_at) }) }}</p>
        <div v-if="item.delist_requested_at && item.sale_status !== 'sold'" class="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-900/40 dark:bg-amber-950/20 dark:text-amber-300">
          {{ t('admin.supply.review.delistRequested', { reason: item.delist_request_reason }) }}
        </div>

        <p v-if="item.delivery_status === 'replaced' || item.delivery_status === 'refunded' || item.refund_kind" class="rounded-md border border-border bg-muted/30 px-3 py-2 text-sm">
          {{ item.refund_kind ? t(`admin.supply.afterSale.refundKinds.${item.refund_kind}`) : t(`admin.supply.afterSale.deliveryStatuses.${item.delivery_status}`) }}
        </p>
        <div v-if="item.violation" class="rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm">
          <p class="font-medium text-destructive">{{ t('admin.supply.violation.marked', { kind: t(`admin.supply.violation.kinds.${item.violation.kind}`) }) }}</p>
          <p class="mt-1 break-words">{{ t('admin.supply.reason') }}: {{ item.violation.reason }}</p>
          <p class="mt-1 break-words">{{ t('admin.supply.violation.basisLabel') }}: {{ item.violation.basis }}</p>
          <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.supply.afterSale.operator', { id: item.violation.admin_id, time: formatDate(item.violation.created_at) }) }}</p>
          <Button v-if="authStore.isSuper" size="sm" variant="outline" class="mt-2" @click="askReason('revokeViolation')">{{ t('admin.supply.review.revokeViolation') }}</Button>
        </div>
        <ul v-if="revokedViolations.length > 0" class="space-y-2 text-sm">
          <li v-for="entry in revokedViolations" :key="entry.id" class="rounded-md border border-border px-3 py-2">
            <p>{{ t('admin.supply.violation.revoked', { kind: t(`admin.supply.violation.kinds.${entry.kind}`), reason: entry.revoke_reason }) }}</p>
            <p class="mt-1 break-words text-xs text-muted-foreground">{{ t('admin.supply.reason') }}: {{ entry.reason }} · {{ t('admin.supply.violation.basisLabel') }}: {{ entry.basis }}</p>
            <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.supply.afterSale.operator', { id: entry.revoked_by ?? '', time: formatDate(entry.revoked_at ?? '') }) }}</p>
          </li>
        </ul>

        <section v-if="!editing">
          <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
            <h3 class="text-sm font-medium">{{ t('admin.supply.review.credentials') }}</h3>
            <div class="flex gap-2">
              <Button v-if="revealed" size="sm" variant="outline" @click="revealed = null">{{ t('admin.supply.review.hide') }}</Button>
              <Button v-else-if="canReveal && !item.purged_at" size="sm" variant="outline" @click="askReason('reveal')">{{ t('admin.supply.review.reveal') }}</Button>
            </div>
          </div>
          <dl class="divide-y divide-border rounded-md border border-border text-sm">
            <template v-for="field in item.account_type.fields" :key="field.key">
              <div v-if="item.masked_fields[field.key]" class="grid grid-cols-1 gap-1 px-3 py-2 sm:grid-cols-[11rem_1fr]">
                <dt class="text-muted-foreground">{{ getLocalizedText(field.labels) }}</dt>
                <dd class="break-all font-mono text-xs leading-5">{{ revealed ? revealed[field.key] : item.masked_fields[field.key] }}</dd>
              </div>
            </template>
            <div class="grid grid-cols-1 gap-1 px-3 py-2 sm:grid-cols-[11rem_1fr]">
              <dt class="text-muted-foreground">{{ t('admin.supply.fields.supply_price') }}</dt>
              <dd class="font-medium tabular-nums">{{ item.supply_price }}</dd>
            </div>
            <div v-if="canViewProof && !item.purged_at" class="grid grid-cols-1 gap-1 px-3 py-2 sm:grid-cols-[11rem_1fr]">
              <dt class="text-muted-foreground">{{ t('admin.supply.fields.payment_proof') }}</dt>
              <dd>
                <Button v-if="!proof" size="sm" variant="outline" @click="loadProof">{{ t('admin.supply.review.viewProof') }}</Button>
                <a v-else :href="proof.url" target="_blank" rel="noopener" class="text-primary underline underline-offset-2">
                  <img v-if="proof.isImage" :src="proof.url" :alt="t('admin.supply.fields.payment_proof')" class="max-h-80 rounded-md border border-border" />
                  <template v-else>{{ t('admin.supply.review.openProof') }}</template>
                </a>
              </dd>
            </div>
          </dl>
        </section>

        <form v-else class="space-y-4" @submit.prevent="saveEdit">
          <SupplyFieldInputs v-model="editValues" v-model:cleared="editCleared" :fields="item.account_type.fields" :errors="editErrors" :masked="item.masked_fields" />
          <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <div>
              <label for="supply-edit-price" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.fields.supply_price') }}</label>
              <Input id="supply-edit-price" v-model="editPrice" inputmode="decimal" />
              <p v-for="error in editErrors.filter((entry) => entry.field === 'supply_price')" :key="error.code" class="mt-1 text-xs text-destructive">{{ error.message }}</p>
            </div>
            <div>
              <span class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.entry.replaceProof') }}</span>
              <FileInput :accept="PROOF_ACCEPT" :button-text="t('admin.supply.entry.chooseProof')" @change="(files) => (editProof = files?.[0] ?? null)" />
            </div>
          </div>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" :disabled="busy" @click="editing = false">{{ t('admin.common.cancel') }}</Button>
            <Button type="submit" :disabled="busy">{{ t('admin.common.save') }}</Button>
          </div>
        </form>

        <section>
          <h3 class="mb-2 text-sm font-medium">{{ t('admin.supply.review.history') }}</h3>
          <p v-if="item.history.length === 0" class="text-sm text-muted-foreground">{{ t('admin.supply.review.noHistory') }}</p>
          <ul v-else class="space-y-2 text-sm">
            <li v-for="entry in item.history" :key="entry.item_id" class="rounded-md border border-border px-3 py-2">
              #{{ entry.item_id }} · {{ entry.supplier_name }} · {{ t(`admin.supply.statuses.${entry.status}`) }} · {{ formatDate(entry.updated_at) }}
              <p v-if="entry.status_reason" class="mt-1 text-muted-foreground">{{ supplyReasonText(entry.status_reason, t) }}</p>
            </li>
          </ul>
        </section>

        <section v-if="canReview && item.status === 'pending' && !editing" class="space-y-3 rounded-md border border-border p-3 sm:p-4">
          <h3 class="text-sm font-medium">{{ t('admin.supply.review.title') }}</h3>
          <p class="text-xs text-muted-foreground">{{ t('admin.supply.review.hint') }}</p>
          <label v-for="check in item.required_checks" :key="check" class="flex items-start gap-2 text-sm">
            <Checkbox class="mt-0.5" :model-value="checks.includes(check)" @update:model-value="(value) => toggleCheck(check, value)" />
            <span>{{ t(`admin.supply.checks.${check}`) }}</span>
          </label>
          <label class="flex items-start gap-2 text-sm">
            <Checkbox v-model="priceConfirmed" class="mt-0.5" />
            <span>{{ t('admin.supply.review.confirmPrice', { price: item.supply_price }) }}</span>
          </label>
          <div class="flex flex-wrap justify-end gap-2">
            <template v-if="canEditSelf">
              <Button variant="outline" :disabled="busy" @click="withdraw">{{ t('admin.supply.review.withdraw') }}</Button>
              <Button variant="outline" :disabled="busy" @click="startEdit">{{ t('admin.common.edit') }}</Button>
            </template>
            <Button variant="destructive" :disabled="busy" @click="askReason('reject')">{{ t('admin.supply.review.reject') }}</Button>
            <Button :disabled="busy || !canApprove" @click="approve">{{ t('admin.supply.review.approve') }}</Button>
          </div>
        </section>

        <div v-if="canReview && item.status === 'approved' && item.sale_status !== 'sold'" class="flex flex-wrap justify-end gap-2">
          <Button v-if="item.sale_status === 'unlisted'" :disabled="busy" @click="publish">{{ t('admin.supply.review.publish') }}</Button>
          <Button v-if="item.delist_requested_at" variant="outline" @click="askReason('dismiss')">{{ t('admin.supply.review.dismiss') }}</Button>
          <Button v-if="item.sale_status !== 'pending_delist'" variant="destructive" @click="askReason('delist')">{{ t('admin.supply.review.delist') }}</Button>
        </div>

        <div v-if="canMarkViolation && !item.violation && !editing" class="flex justify-end border-t border-border pt-4">
          <Button size="sm" variant="outline" @click="violating = true">{{ t('admin.supply.violation.mark') }}</Button>
        </div>
      </div>

      <SupplyReasonDialog
        v-model:open="reasonOpen"
        :title="t(`admin.supply.review.${reasonAction}`)"
        :description="t(`admin.supply.review.${reasonAction}Hint`)"
        :destructive="reasonAction === 'reject' || reasonAction === 'delist'"
        :run="runReason"
      />
      <ViolationDialog :target="violationTarget" @close="violating = false" @marked="reloadAfterViolation" />
    </DialogScrollContent>
  </Dialog>
</template>
