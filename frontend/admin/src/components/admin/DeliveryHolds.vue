<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { accountAfterSaleAPI, type AccountDeliveryHold } from '@/api/accountAfterSale'
import ListPagination from '@/components/ListPagination.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import SupplyReasonDialog from '@/components/admin/SupplyReasonDialog.vue'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useListPage } from '@/composables/useListPage'
import { useAdminAuthStore } from '@/stores/auth'
import { adminUrl } from '@/utils/adminBase'
import { formatDate, formatMoney, getLocalizedText } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'

const { t } = useI18n()
const authStore = useAdminAuthStore()
const canRedeliver = computed(() => authStore.hasPermission('POST:/admin/orders/:id/redeliver-accounts'))
const canRefund = computed(() => authStore.hasPermission('POST:/admin/orders/:id/refund-held-accounts'))

const { loading, items, pagination, fetchData, changePage, refresh } = useListPage<AccountDeliveryHold>({
  fetchFn: async (page) => {
    const response = await accountAfterSaleAPI.holds({ page, page_size: 20 })
    return { items: (response.data.data as AccountDeliveryHold[]) ?? [], pagination: response.data.pagination }
  },
})
onMounted(() => fetchData())

const selected = ref<AccountDeliveryHold | null>(null)
const action = ref<'redeliver' | 'refund'>('redeliver')
const open = ref(false)
const ask = (row: AccountDeliveryHold, next: 'redeliver' | 'refund') => {
  selected.value = row
  action.value = next
  open.value = true
}
const hint = computed(() => {
  if (action.value === 'redeliver' || !selected.value) return t('admin.supply.holds.redeliverHint')
  return t(selected.value.is_guest ? 'admin.supply.holds.refundGuestHint' : 'admin.supply.holds.refundWalletHint', {
    amount: formatMoney(selected.value.refundable_amount, selected.value.currency),
  })
})
const run = async (reason: string) => {
  const orderId = selected.value!.order_id
  try {
    if (action.value === 'redeliver') await accountAfterSaleAPI.redeliver(orderId, reason)
    else await accountAfterSaleAPI.refundHeld(orderId, reason)
    notifySuccess(t('admin.supply.review.done'))
  } finally {
    // 失败多半是库存或订单状态刚变化，一并刷新到最新情况。
    refresh()
  }
}
</script>

<template>
  <div class="space-y-4">
    <p class="text-sm text-muted-foreground">{{ t('admin.supply.holds.subtitle') }}</p>
    <div class="overflow-x-auto">
      <Table class="min-w-[860px]">
        <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
          <TableRow>
            <TableHead class="px-4 py-3">{{ t('admin.supply.afterSale.order') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.supply.spec') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.supply.reason') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.supply.holds.stock') }}</TableHead>
            <TableHead class="px-4 py-3">{{ t('admin.supply.holds.heldAt') }}</TableHead>
            <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.actions') }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-if="loading">
            <TableCell :colspan="6" class="p-0"><TableSkeleton :columns="6" :rows="3" /></TableCell>
          </TableRow>
          <TableRow v-else-if="items.length === 0">
            <TableCell :colspan="6" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.holds.empty') }}</TableCell>
          </TableRow>
          <TableRow v-for="row in items" v-else :key="row.order_id">
            <TableCell class="px-4 py-3 text-xs">
              <a :href="adminUrl(`/orders?order_id=${row.parent_order_id ?? row.order_id}`)" target="_blank" rel="noopener" class="text-primary underline-offset-4 hover:underline">{{ row.order_no }}</a>
              <p class="mt-1 tabular-nums text-muted-foreground">{{ formatMoney(row.refundable_amount, row.currency) }}</p>
            </TableCell>
            <TableCell class="px-4 py-3 text-sm">{{ getLocalizedText(row.product_title) }} × {{ row.quantity }}</TableCell>
            <TableCell class="px-4 py-3 text-xs text-amber-700 dark:text-amber-300">{{ t(`admin.supply.holds.reasons.${row.reason}`) }}</TableCell>
            <TableCell class="px-4 py-3 text-sm tabular-nums">{{ row.available_stock }}</TableCell>
            <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatDate(row.created_at) }}</TableCell>
            <TableCell class="px-4 py-3">
              <div class="flex justify-end gap-2">
                <Button v-if="canRefund" size="sm" variant="outline" @click="ask(row, 'refund')">{{ t('admin.supply.holds.refund') }}</Button>
                <Button v-if="canRedeliver" size="sm" @click="ask(row, 'redeliver')">{{ t('admin.orders.redeliver') }}</Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <ListPagination :page="pagination.page" :total-page="pagination.total_page" :total="pagination.total" @change-page="changePage" />
    <SupplyReasonDialog v-model:open="open" :title="t(action === 'refund' ? 'admin.supply.holds.refund' : 'admin.orders.redeliver')" :description="hint" :destructive="action === 'refund'" :run="run" />
  </div>
</template>
