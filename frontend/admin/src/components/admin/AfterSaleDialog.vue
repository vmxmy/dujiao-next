<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { accountAfterSaleAPI, type AccountAfterSaleDetail } from '@/api/accountAfterSale'
import SupplyReasonDialog from '@/components/admin/SupplyReasonDialog.vue'
import { Button } from '@/components/ui/button'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { useAdminAuthStore } from '@/stores/auth'
import { adminUrl } from '@/utils/adminBase'
import { formatDate, formatMoney, getLocalizedText } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'
import { formatCurrentLocaleSkuSpec } from '@/utils/sku'
import { afterSaleStatusClass } from '@/utils/supply'

const props = defineProps<{ afterSaleId: number | null }>()
const emit = defineEmits<{ close: []; changed: [] }>()

const { t, locale } = useI18n()
const authStore = useAdminAuthStore()
const canHandle = computed(() => authStore.hasPermission('POST:/admin/account-after-sales/:id/refund'))
const canViewScreenshots = computed(() => authStore.hasPermission('GET:/admin/account-after-sales/:id/screenshots/:screenshot_id'))

const detail = ref<AccountAfterSaleDetail | null>(null)
const shots = ref<{ id: number; url: string; isImage: boolean }[]>([])

const clearShots = () => {
  shots.value.forEach((shot) => URL.revokeObjectURL(shot.url))
  shots.value = []
}
onBeforeUnmount(clearShots)

const load = async (id: number) => {
  try {
    detail.value = (await accountAfterSaleAPI.get(id)).data.data as AccountAfterSaleDetail
  } catch {
    emit('close')
  }
}

watch(
  () => props.afterSaleId,
  (id) => {
    detail.value = null
    clearShots()
    if (id) void load(id)
  },
  { immediate: true },
)

const loadShots = async () => {
  const current = detail.value!
  const blobs = await Promise.all(current.screenshot_ids.map(async (id) => ({ id, blob: (await accountAfterSaleAPI.screenshot(current.id, id)).data as Blob })))
  clearShots()
  shots.value = blobs.map(({ id, blob }) => ({ id, url: URL.createObjectURL(blob), isImage: blob.type.startsWith('image/') }))
}

const spec = computed(() =>
  detail.value
    ? [getLocalizedText(detail.value.item.product_title), formatCurrentLocaleSkuSpec(detail.value.item.sku_spec_values ?? undefined, locale.value)].filter(Boolean).join(' / ')
    : '',
)
const canReplace = computed(() => Boolean(detail.value?.in_warranty) && !detail.value!.is_replacement && detail.value!.replacement_stock > 0)
const replaceHint = computed(() => {
  const current = detail.value
  if (!current) return ''
  if (!current.in_warranty) return t('admin.supply.afterSale.outOfWarrantyHint')
  if (current.is_replacement) return t('admin.supply.afterSale.replacedOnceHint')
  if (current.replacement_stock === 0) return t('admin.supply.afterSale.noStockHint')
  return t('admin.supply.afterSale.stockHint', { count: current.replacement_stock })
})
const refundKind = computed(() => (detail.value?.in_warranty ? 'warranty' : 'goodwill'))

type Action = 'replace' | 'refund' | 'reject'
const action = ref<Action>('replace')
const actionOpen = ref(false)
const ask = (next: Action) => {
  action.value = next
  actionOpen.value = true
}
const actionTitle = computed(() => (action.value === 'refund' ? t(`admin.supply.afterSale.refundKinds.${refundKind.value}`) : t(`admin.supply.afterSale.${action.value}`)))
const actionHint = computed(() => {
  const current = detail.value
  if (!current) return ''
  if (action.value !== 'refund') return t(`admin.supply.afterSale.${action.value}Hint`)
  return t(current.is_guest ? 'admin.supply.afterSale.refundGuestHint' : 'admin.supply.afterSale.refundWalletHint', {
    amount: formatMoney(current.refundable_amount, current.currency),
    note: t(`admin.supply.afterSale.refundNotes.${refundKind.value}`),
  })
})
/** 还能换号却直接退款时，服务端要求写明没有换号的原因。 */
const noReplaceLabel = computed(() => (action.value === 'refund' && canReplace.value ? t('admin.supply.afterSale.noReplaceReason') : undefined))
const run = async (reason: string, noReplaceReason: string) => {
  const id = detail.value!.id
  try {
    if (action.value === 'replace') await accountAfterSaleAPI.replace(id, reason)
    else if (action.value === 'refund') await accountAfterSaleAPI.refund(id, { kind: refundKind.value, reason, no_replace_reason: noReplaceReason })
    else await accountAfterSaleAPI.reject(id, reason)
    notifySuccess(t('admin.supply.review.done'))
    emit('changed')
  } finally {
    // 失败多半是别人刚处理过或库存变化，一并刷新到最新情况。
    await load(id)
  }
}
</script>

<template>
  <Dialog :open="afterSaleId !== null" @update:open="(value) => { if (!value) emit('close') }">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-2xl p-4 sm:p-6">
      <DialogHeader>
        <DialogTitle class="flex flex-wrap items-center gap-2">
          {{ t('admin.supply.afterSale.one') }} #{{ afterSaleId }}
          <span v-if="detail" class="inline-flex rounded-full border px-2 py-0.5 text-xs font-normal" :class="afterSaleStatusClass(detail.status)">{{ t(`admin.supply.afterSale.statuses.${detail.status}`) }}</span>
        </DialogTitle>
        <DialogDescription>{{ spec }}</DialogDescription>
      </DialogHeader>

      <div v-if="detail" class="space-y-5">
        <dl class="divide-y divide-border rounded-md border border-border text-sm [&>div]:grid [&>div]:grid-cols-1 [&>div]:gap-1 [&>div]:px-3 [&>div]:py-2 sm:[&>div]:grid-cols-[9rem_1fr] [&_dt]:text-muted-foreground">
          <div>
            <dt>{{ t('admin.supply.afterSale.order') }}</dt>
            <dd class="break-all"><a :href="adminUrl(`/orders?order_id=${detail.parent_order_id ?? detail.order_id}`)" target="_blank" rel="noopener" class="text-primary underline-offset-4 hover:underline">{{ detail.order_no }}</a></dd>
          </div>
          <div>
            <dt>{{ t('admin.supply.item') }}</dt>
            <dd>#{{ detail.item.item_id }} · <span class="font-mono text-xs">{{ detail.item.login_account }}</span> · {{ detail.item.supplier_name }}</dd>
          </div>
          <div>
            <dt>{{ t('admin.supply.afterSale.deliveredAt') }}</dt>
            <dd>{{ formatDate(detail.delivered_at) }}</dd>
          </div>
          <div>
            <dt>{{ t('admin.supply.afterSale.firstContactAt') }}</dt>
            <dd>
              {{ formatDate(detail.first_contact_at) }}
              <span class="ml-1 font-medium" :class="detail.in_warranty ? 'text-emerald-700 dark:text-emerald-300' : 'text-amber-700 dark:text-amber-300'">{{ t(detail.in_warranty ? 'admin.supply.afterSale.inWarranty' : 'admin.supply.afterSale.outOfWarranty') }}</span>
            </dd>
          </div>
          <div>
            <dt>{{ t('admin.supply.reason') }}</dt>
            <dd class="whitespace-pre-wrap break-words">{{ detail.reason }}</dd>
          </div>
          <div>
            <dt>{{ t('admin.supply.afterSale.screenshots') }}</dt>
            <dd>
              <Button v-if="canViewScreenshots && shots.length === 0" size="sm" variant="outline" @click="loadShots">{{ t('admin.supply.afterSale.viewScreenshots', { count: detail.screenshot_ids.length }) }}</Button>
              <span v-else-if="!canViewScreenshots">{{ detail.screenshot_ids.length }}</span>
              <div class="flex flex-wrap gap-2">
                <a v-for="shot in shots" :key="shot.id" :href="shot.url" target="_blank" rel="noopener" class="text-primary underline underline-offset-2">
                  <img v-if="shot.isImage" :src="shot.url" :alt="`${t('admin.supply.afterSale.screenshots')} #${shot.id}`" class="max-h-48 rounded-md border border-border" />
                  <template v-else>{{ t('admin.supply.review.openProof') }}</template>
                </a>
              </div>
            </dd>
          </div>
          <div>
            <dt>{{ t('admin.supply.afterSale.registeredBy') }}</dt>
            <dd>{{ t('admin.supply.afterSale.operator', { id: detail.created_by, time: formatDate(detail.created_at) }) }}</dd>
          </div>
          <template v-if="detail.status !== 'open'">
            <div>
              <dt>{{ t('admin.supply.afterSale.resolution') }}</dt>
              <dd class="whitespace-pre-wrap break-words">
                {{ detail.resolution }}
                <p class="text-xs text-muted-foreground">{{ t('admin.supply.afterSale.operator', { id: detail.resolved_by ?? '', time: formatDate(detail.resolved_at ?? '') }) }}</p>
              </dd>
            </div>
            <div v-if="detail.no_replace_reason">
              <dt>{{ t('admin.supply.afterSale.noReplaceReason') }}</dt>
              <dd class="whitespace-pre-wrap break-words">{{ detail.no_replace_reason }}</dd>
            </div>
            <div v-if="detail.replacement">
              <dt>{{ t('admin.supply.afterSale.replacement') }}</dt>
              <dd>#{{ detail.replacement.item_id }} · <span class="font-mono text-xs">{{ detail.replacement.login_account }}</span> · {{ detail.replacement.supplier_name }}</dd>
            </div>
            <div v-if="detail.refund_kind">
              <dt>{{ t(`admin.supply.afterSale.refundKinds.${detail.refund_kind}`) }}</dt>
              <dd class="tabular-nums">{{ formatMoney(detail.refund_amount ?? '', detail.currency) }}</dd>
            </div>
          </template>
        </dl>

        <section v-if="canHandle && detail.status === 'open'" class="space-y-3">
          <p class="text-sm text-muted-foreground">{{ replaceHint }}</p>
          <div class="flex flex-wrap justify-end gap-2">
            <Button variant="outline" @click="ask('reject')">{{ t('admin.supply.afterSale.reject') }}</Button>
            <Button :variant="canReplace ? 'outline' : 'default'" @click="ask('refund')">{{ t(`admin.supply.afterSale.refundKinds.${refundKind}`) }}（{{ formatMoney(detail.refundable_amount, detail.currency) }}）</Button>
            <Button v-if="canReplace" @click="ask('replace')">{{ t('admin.supply.afterSale.replace') }}</Button>
          </div>
        </section>
      </div>

      <SupplyReasonDialog v-model:open="actionOpen" :title="actionTitle" :description="actionHint" :destructive="action === 'refund'" :extra-label="noReplaceLabel" :run="run" />
    </DialogScrollContent>
  </Dialog>
</template>
