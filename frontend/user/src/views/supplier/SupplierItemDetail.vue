<template>
  <div class="space-y-5">
    <RouterLink to="/supplier" class="theme-pill-link pl-2.5 pr-3.5"><ChevronLeft class="h-3.5 w-3.5" aria-hidden="true" />{{ t('supplierConsole.nav.items') }}</RouterLink>
    <Alert v-if="error" variant="destructive"><AlertDescription>{{ error }}</AlertDescription></Alert>
    <ResellerPageState v-if="!item && !error" loading :title="t('resellerConsole.common.loading')" />

    <template v-if="item">
      <ResellerSectionHeader :title="`${t('supplierConsole.item')} #${item.id}`" :description="`${productLabel(item)} · ${t('supplierConsole.batch')} #${item.batch_id}`">
        <template #actions>
          <ResellerStatusBadge :label="t(supplierStatusKey(item))" :tone="supplierStatusTone(item)" />
        </template>
      </ResellerSectionHeader>

      <Alert v-if="notice"><AlertDescription>{{ notice }}</AlertDescription></Alert>

      <Card v-if="!editing" class="p-4 sm:p-6">
        <dl class="divide-y text-sm">
          <template v-for="field in item.account_type.fields" :key="field.key">
            <div v-if="item.masked_fields[field.key]" class="grid grid-cols-1 gap-1 py-2.5 sm:grid-cols-[12rem_1fr]">
              <dt class="text-muted-foreground">{{ supplierText(field.labels) }}</dt>
              <dd class="break-all font-mono text-xs leading-5">{{ item.masked_fields[field.key] }}</dd>
            </div>
          </template>
          <div class="grid grid-cols-1 gap-1 py-2.5 sm:grid-cols-[12rem_1fr]">
            <dt class="text-muted-foreground">{{ t('supplierConsole.fields.supply_price') }}</dt>
            <dd class="tabular-nums">{{ item.supply_price }}</dd>
          </div>
          <div class="grid grid-cols-1 gap-1 py-2.5 sm:grid-cols-[12rem_1fr]">
            <dt class="text-muted-foreground">{{ t('supplierConsole.fields.payment_proof') }}</dt>
            <dd>
              <span v-if="item.purged_at" class="text-muted-foreground">{{ t('supplierConsole.detail.purged') }}</span>
              <Button v-else-if="!proof" variant="outline" size="sm" @click="loadProof">{{ t('supplierConsole.detail.viewProof') }}</Button>
              <a v-else :href="proof.url" target="_blank" rel="noopener" class="underline underline-offset-2">
                <img v-if="proof.isImage" :src="proof.url" :alt="t('supplierConsole.fields.payment_proof')" class="max-h-80 rounded-xl border" />
                <template v-else>{{ t('supplierConsole.detail.openProof') }}</template>
              </a>
            </dd>
          </div>
        </dl>
        <p class="mt-3 text-xs text-muted-foreground">{{ t('supplierConsole.detail.maskedHint') }}</p>
        <div v-if="item.status === 'pending'" class="mt-5 flex flex-wrap justify-end gap-2">
          <Button variant="outline" :disabled="busy" @click="withdraw">{{ t('supplierConsole.detail.withdraw') }}</Button>
          <Button :disabled="busy" @click="startEdit">{{ t('supplierConsole.edit.title') }}</Button>
        </div>
      </Card>

      <Card v-else class="p-4 sm:p-6">
        <form class="space-y-6" @submit.prevent="saveEdit">
          <p class="text-sm text-muted-foreground">{{ t('supplierConsole.edit.hint') }}</p>
          <SupplierFieldInputs v-model="values" v-model:cleared="cleared" :fields="item.account_type.fields" :errors="errors" :masked="item.masked_fields" />
          <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <FormField :label="t('supplierConsole.fields.supply_price')" required :error="errors.find((entry) => entry.field === 'supply_price')?.message">
              <template #default="{ id }"><Input :id="id" v-model="supplyPrice" inputmode="decimal" autocomplete="off" /></template>
            </FormField>
            <FormField :label="t('supplierConsole.edit.replaceProof')" :hint="t('supplierConsole.submit.proofHint')">
              <SupplierFilePicker v-model="proofFiles" :accept="PROOF_ACCEPT" :label="t('supplierConsole.submit.chooseFile')" />
            </FormField>
          </div>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" :disabled="busy" @click="editing = false">{{ t('supplierConsole.edit.cancel') }}</Button>
            <Button type="submit" :disabled="busy">{{ t('supplierConsole.edit.save') }}</Button>
          </div>
        </form>
      </Card>

      <Card v-if="canRequestDelist(item)" class="p-4 sm:p-6">
        <form class="space-y-3" @submit.prevent="requestDelist">
          <h2 class="text-base font-bold">{{ t('supplierConsole.detail.delistTitle') }}</h2>
          <p class="text-sm text-muted-foreground">{{ t('supplierConsole.detail.delistHint') }}</p>
          <FormField :label="t('supplierConsole.fields.reason')" required>
            <template #default="{ id }"><Textarea :id="id" v-model="delistReason" rows="3" maxlength="500" /></template>
          </FormField>
          <div class="flex justify-end"><Button type="submit" variant="outline" :disabled="busy || !delistReason.trim()">{{ t('supplierConsole.detail.delistSubmit') }}</Button></div>
        </form>
      </Card>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { ChevronLeft } from 'lucide-vue-next'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { supplierAPI, type SupplierItemDetail, type SupplierRowError } from '../../api/supplier'
import FormField from '../../components/FormField.vue'
import ResellerPageState from '../../components/reseller-console/ResellerPageState.vue'
import ResellerSectionHeader from '../../components/reseller-console/ResellerSectionHeader.vue'
import ResellerStatusBadge from '../../components/reseller-console/ResellerStatusBadge.vue'
import SupplierFieldInputs from '../../components/supplier/SupplierFieldInputs.vue'
import SupplierFilePicker from '../../components/supplier/SupplierFilePicker.vue'
import { useSupplierText } from '../../composables/supplier/useSupplierText'
import { useConfirmDialog } from '../../composables/useConfirmDialog'
import { toast } from '../../composables/useToast'
import { canRequestDelist, changedValues, PROOF_ACCEPT, supplierStatusKey, supplierStatusTone } from '../../utils/supplierConsole'

const { t } = useI18n()
const route = useRoute()
const { confirm } = useConfirmDialog()
const { supplierText, productLabel, reasonText } = useSupplierText()

const item = ref<SupplierItemDetail | null>(null)
const error = ref('')
const busy = ref(false)
const editing = ref(false)
const values = ref<Record<string, string>>({})
const cleared = ref<string[]>([])
const supplyPrice = ref('')
const proofFiles = ref<File[]>([])
const errors = ref<SupplierRowError[]>([])
const delistReason = ref('')
const proof = ref<{ url: string; isImage: boolean } | null>(null)

const notice = computed(() => {
  if (!item.value) return ''
  if (item.value.status_reason) return `${t('supplierConsole.fields.reason')}: ${reasonText(item.value.status_reason)}`
  if (item.value.sale_status === 'sold') return ''
  if (item.value.delist_requested_at) return t('supplierConsole.detail.delistPending', { reason: item.value.delist_request_reason })
  if (item.value.delist_dismiss_reason) return t('supplierConsole.detail.delistDismissed', { reason: item.value.delist_dismiss_reason })
  return ''
})

const clearProof = () => {
  if (proof.value) URL.revokeObjectURL(proof.value.url)
  proof.value = null
}
onBeforeUnmount(clearProof)

/** 执行一个操作；失败时把后端给出的原因显示在页面顶部。 */
const run = async (action: () => Promise<void>) => {
  busy.value = true
  error.value = ''
  try {
    await action()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t('common.api.requestFailed')
  } finally {
    busy.value = false
  }
}

const load = async () => {
  clearProof()
  editing.value = false
  item.value = (await supplierAPI.item(Number(route.params.id))).data.data
}
watch(() => route.params.id, () => { item.value = null; void run(load) }, { immediate: true })

const loadProof = () =>
  run(async () => {
    const blob = (await supplierAPI.proof(item.value!.payment_proof_id)).data as Blob
    clearProof()
    proof.value = { url: URL.createObjectURL(blob), isImage: blob.type.startsWith('image/') }
  })

const startEdit = () => {
  values.value = {}
  cleared.value = []
  errors.value = []
  proofFiles.value = []
  supplyPrice.value = item.value!.supply_price
  editing.value = true
}

const saveEdit = () =>
  run(async () => {
    const file = proofFiles.value[0]
    const proofId = file ? ((await supplierAPI.uploadProof(file)).data.data.id as number) : 0
    const response = await supplierAPI.updateItem(item.value!.id, {
      revision: item.value!.revision,
      values: changedValues(values.value, cleared.value),
      supply_price: supplyPrice.value,
      payment_proof_id: proofId,
    })
    errors.value = response.data.data.errors
    if (errors.value.length > 0) return
    toast.success(t('supplierConsole.edit.saved'))
    await load()
  })

const withdraw = async () => {
  const confirmed = await confirm({ title: t('supplierConsole.detail.withdraw'), message: t('supplierConsole.detail.withdrawConfirm'), variant: 'danger' })
  if (!confirmed) return
  await run(async () => {
    await supplierAPI.withdrawItem(item.value!.id)
    await load()
  })
}

const requestDelist = () =>
  run(async () => {
    await supplierAPI.requestDelist(item.value!.id, delistReason.value.trim())
    delistReason.value = ''
    await load()
  })
</script>
