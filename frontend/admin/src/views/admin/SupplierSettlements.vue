<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { PAYABLE_STATUSES, PAYMENT_METHODS, supplierSettlementAPI, type PayableStatus, type SupplierBalance, type SupplierPayable, type SupplierPayment } from '@/api/supplierSettlement'
import ListPagination from '@/components/ListPagination.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import SupplyReasonDialog from '@/components/admin/SupplyReasonDialog.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { useListPage } from '@/composables/useListPage'
import { useAdminAuthStore } from '@/stores/auth'
import { formatDate, getLocalizedText, toRFC3339 } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'
import { isNegativeAmount, isZeroAmount, settlePayment } from '@/utils/settlement'
import { formatCurrentLocaleSkuSpec } from '@/utils/sku'
import { payableStatusClass } from '@/utils/supply'

const ALL = '__all__'
/** 与服务端单页上限一致，便于一次勾选。 */
const PAYABLE_PAGE_SIZE = 100

const { t, locale } = useI18n()
const authStore = useAdminAuthStore()
const canPay = computed(() => authStore.hasPermission('POST:/admin/supplier-settlements/payments'))
const canReverse = computed(() => authStore.hasPermission('POST:/admin/supplier-settlements/payments/:id/reverse'))

const suppliers = useListPage<SupplierBalance>({
  fetchFn: async (page) => {
    const response = await supplierSettlementAPI.balances({ page, page_size: 20 })
    return { items: ((response.data.data as SupplierBalance[]) ?? []).filter((row) => !row.is_self), pagination: response.data.pagination }
  },
})
const selected = ref<SupplierBalance | null>(null)
const view = ref<'payables' | 'payments'>('payables')
const status = ref<PayableStatus | typeof ALL>('unpaid')
const selectedIds = ref<number[]>([])

const payables = useListPage<SupplierPayable>({
  pageSize: PAYABLE_PAGE_SIZE,
  fetchFn: async (page) => {
    selectedIds.value = []
    const response = await supplierSettlementAPI.payables({
      supplier_id: selected.value!.supplier_id,
      page,
      page_size: PAYABLE_PAGE_SIZE,
      status: status.value === ALL ? undefined : status.value,
    })
    return { items: (response.data.data as SupplierPayable[]) ?? [], pagination: response.data.pagination }
  },
})
const payments = useListPage<SupplierPayment>({
  fetchFn: async (page) => {
    const response = await supplierSettlementAPI.payments({ supplier_id: selected.value!.supplier_id, page, page_size: 20 })
    return { items: (response.data.data as SupplierPayment[]) ?? [], pagination: response.data.pagination }
  },
})
const { loading: suppliersLoading, items: supplierRows, pagination: supplierPages } = suppliers
const { loading: payablesLoading, items: payableRows, pagination: payablePages } = payables
const { loading: paymentsLoading, items: paymentRows, pagination: paymentPages } = payments

const loadCurrent = () => (view.value === 'payables' ? payables.fetchData() : payments.fetchData())
const select = (row: SupplierBalance) => {
  selected.value = row
  void loadCurrent()
}
const switchView = (next: string | number) => {
  view.value = next as 'payables' | 'payments'
  void loadCurrent()
}
/** 付款或冲正后余额会变，重新取一次并保持选中的供应商。 */
const reload = async () => {
  await suppliers.fetchData(supplierPages.value.page)
  selected.value = supplierRows.value.find((row) => row.supplier_id === selected.value?.supplier_id) ?? selected.value
  await loadCurrent()
}
onMounted(() => suppliers.fetchData())

const unpaidIds = computed(() => payableRows.value.filter((row) => row.status === 'unpaid').map((row) => row.id))
const toggleAll = (value: boolean | 'indeterminate') => {
  selectedIds.value = value === true ? unpaidIds.value : []
}
const toggle = (id: number, value: boolean | 'indeterminate') => {
  selectedIds.value = value === true ? [...selectedIds.value, id] : selectedIds.value.filter((entry) => entry !== id)
}
const due = computed(() =>
  settlePayment(
    payableRows.value.filter((row) => selectedIds.value.includes(row.id)).map((row) => row.amount),
    selected.value?.debt ?? '0.00',
  ),
)
const offsetOnly = computed(() => isZeroAmount(due.value.paid))
const canOpenPay = computed(() => canPay.value && (selectedIds.value.length > 0 || isNegativeAmount(selected.value?.debt ?? '0.00')))

const payOpen = ref(false)
const paying = ref(false)
const form = reactive({ method: '', reference: '', paidAt: '', note: '' })
const openPay = () => {
  Object.assign(form, { method: '', reference: '', paidAt: '', note: '' })
  payOpen.value = true
}
const canSubmitPay = computed(() => Boolean(form.paidAt) && (offsetOnly.value || (Boolean(form.method) && Boolean(form.reference.trim()))))
const submitPay = async () => {
  paying.value = true
  try {
    await supplierSettlementAPI.pay({
      supplier_id: selected.value!.supplier_id,
      payable_ids: selectedIds.value,
      gross_amount: due.value.gross,
      offset_amount: due.value.offset,
      paid_amount: due.value.paid,
      method: form.method,
      reference: form.reference.trim(),
      paid_at: toRFC3339(form.paidAt) ?? '',
      note: form.note.trim(),
    })
    notifySuccess(t('admin.supply.settlement.paid'))
    payOpen.value = false
    await reload()
  } catch {
    // 请求层已提示错误；应结或欠款可能已变化，保留表单供核对
  } finally {
    paying.value = false
  }
}

const reversing = ref<SupplierPayment | null>(null)
const reverseOpen = ref(false)
const askReverse = (row: SupplierPayment) => {
  reversing.value = row
  reverseOpen.value = true
}
const reverse = async (reason: string) => {
  await supplierSettlementAPI.reverse(reversing.value!.id, reason)
  notifySuccess(t('admin.supply.review.done'))
  await reload()
}

const productLabel = (row: SupplierPayable) =>
  [getLocalizedText(row.product_title), formatCurrentLocaleSkuSpec(row.sku_spec_values ?? undefined, locale.value)].filter(Boolean).join(' / ')
</script>

<template>
  <div class="space-y-6">
    <div>
      <h1 class="text-2xl font-semibold">{{ t('admin.supply.settlement.title') }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.supply.settlement.subtitle') }}</p>
    </div>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div class="overflow-x-auto">
        <Table class="min-w-[640px]">
          <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="px-4 py-3">{{ t('admin.supply.supplier') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.settlement.payable') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.settlement.debt') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.settlement.totalPaid') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.actions') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-if="suppliersLoading && supplierRows.length === 0">
              <TableCell :colspan="5" class="p-0"><TableSkeleton :columns="5" :rows="3" /></TableCell>
            </TableRow>
            <TableRow v-else-if="supplierRows.length === 0">
              <TableCell :colspan="5" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.settlement.noSuppliers') }}</TableCell>
            </TableRow>
            <TableRow v-for="row in supplierRows" v-else :key="row.supplier_id" :class="row.supplier_id === selected?.supplier_id ? 'bg-muted/40' : ''">
              <TableCell class="px-4 py-3 text-sm">
                {{ row.supplier_name }}
                <span v-if="row.status === 'disabled'" class="ml-1 text-xs text-muted-foreground">{{ t('admin.supply.suppliers.statuses.disabled') }}</span>
              </TableCell>
              <TableCell class="px-4 py-3 text-right text-sm tabular-nums">{{ row.payable }}</TableCell>
              <TableCell class="px-4 py-3 text-right text-sm tabular-nums" :class="isZeroAmount(row.debt) ? '' : 'font-medium text-destructive'">{{ row.debt }}</TableCell>
              <TableCell class="px-4 py-3 text-right text-sm tabular-nums">{{ row.paid }}</TableCell>
              <TableCell class="px-4 py-3 text-right">
                <Button size="sm" variant="outline" @click="select(row)">{{ t('admin.supply.settlement.open') }}</Button>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <ListPagination :page="supplierPages.page" :total-page="supplierPages.total_page" :total="supplierPages.total" @change-page="suppliers.changePage" />
    </section>

    <section v-if="selected" class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="text-lg font-semibold">{{ selected.supplier_name }}</h2>
        <Tabs :model-value="view" @update:model-value="switchView">
          <TabsList>
            <TabsTrigger value="payables">{{ t('admin.supply.settlement.payables') }}</TabsTrigger>
            <TabsTrigger value="payments">{{ t('admin.supply.settlement.payments') }}</TabsTrigger>
          </TabsList>
        </Tabs>
        <Select v-if="view === 'payables'" v-model="status" @update:model-value="payables.fetchData()">
          <SelectTrigger class="h-9 w-36" :aria-label="t('admin.supply.status')"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem :value="ALL">{{ t('admin.supply.items.allStatuses') }}</SelectItem>
            <SelectItem v-for="value in PAYABLE_STATUSES" :key="value" :value="value">{{ t(`admin.supply.settlement.statuses.${value}`) }}</SelectItem>
          </SelectContent>
        </Select>
        <div v-if="view === 'payables' && canOpenPay" class="flex flex-wrap items-center gap-3 sm:ml-auto">
          <span class="text-sm tabular-nums text-muted-foreground">{{ t('admin.supply.settlement.formula', due) }}</span>
          <Button size="sm" @click="openPay">{{ t('admin.supply.settlement.pay') }}</Button>
        </div>
      </div>

      <template v-if="view === 'payables'">
        <div class="overflow-x-auto">
          <Table class="min-w-[760px]">
            <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
              <TableRow>
                <TableHead class="w-10 px-4 py-3">
                  <Checkbox v-if="canPay && unpaidIds.length > 0" :aria-label="t('admin.supply.settlement.selectAll')" :model-value="selectedIds.length === unpaidIds.length" @update:model-value="toggleAll" />
                </TableHead>
                <TableHead class="px-4 py-3">ID</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.item') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.spec') }}</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.settlement.amount') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.status') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.settlement.accruedAt') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-if="payablesLoading">
                <TableCell :colspan="7" class="p-0"><TableSkeleton :columns="7" :rows="4" /></TableCell>
              </TableRow>
              <TableRow v-else-if="payableRows.length === 0">
                <TableCell :colspan="7" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.settlement.noPayables') }}</TableCell>
              </TableRow>
              <TableRow v-for="row in payableRows" v-else :key="row.id">
                <TableCell class="w-10 px-4 py-3">
                  <Checkbox v-if="canPay && row.status === 'unpaid'" :aria-label="`#${row.id}`" :model-value="selectedIds.includes(row.id)" @update:model-value="(value) => toggle(row.id, value)" />
                </TableCell>
                <TableCell class="px-4 py-3 text-xs">#{{ row.id }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">#{{ row.item_id }} <span class="font-mono">{{ row.login_account }}</span></TableCell>
                <TableCell class="px-4 py-3 text-sm">{{ productLabel(row) }}</TableCell>
                <TableCell class="px-4 py-3 text-right text-sm tabular-nums">{{ row.amount }}</TableCell>
                <TableCell class="px-4 py-3">
                  <span class="inline-flex whitespace-nowrap rounded-full border px-2 py-0.5 text-xs" :class="payableStatusClass(row.status)">{{ t(`admin.supply.settlement.statuses.${row.status}`) }}</span>
                  <p v-if="row.cause" class="mt-1 max-w-56 break-words text-xs text-muted-foreground">{{ t(`admin.supply.settlement.causes.${row.cause}`) }}<template v-if="row.reason">：{{ row.reason }}</template></p>
                </TableCell>
                <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatDate(row.created_at) }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <ListPagination :page="payablePages.page" :total-page="payablePages.total_page" :total="payablePages.total" @change-page="payables.changePage" />
      </template>

      <template v-else>
        <div class="overflow-x-auto">
          <Table class="min-w-[820px]">
            <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
              <TableRow>
                <TableHead class="px-4 py-3">ID</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.settlement.gross') }}</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.settlement.offset') }}</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.settlement.actual') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.settlement.method') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.settlement.paidAt') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.settlement.note') }}</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.actions') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-if="paymentsLoading">
                <TableCell :colspan="8" class="p-0"><TableSkeleton :columns="8" :rows="4" /></TableCell>
              </TableRow>
              <TableRow v-else-if="paymentRows.length === 0">
                <TableCell :colspan="8" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.settlement.noPayments') }}</TableCell>
              </TableRow>
              <TableRow v-for="row in paymentRows" v-else :key="row.id">
                <TableCell class="px-4 py-3 text-xs">
                  #{{ row.id }}
                  <p v-if="row.reverses_id" class="mt-1 text-amber-700 dark:text-amber-300">{{ t('admin.supply.settlement.reversalOf', { id: row.reverses_id }) }}</p>
                  <p v-else class="mt-1 text-muted-foreground">{{ t('admin.supply.settlement.covers', { count: row.payable_ids?.length ?? 0 }) }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-right text-sm tabular-nums">{{ row.gross_amount }}</TableCell>
                <TableCell class="px-4 py-3 text-right text-sm tabular-nums">{{ row.offset_amount }}</TableCell>
                <TableCell class="px-4 py-3 text-right text-sm font-medium tabular-nums">{{ row.paid_amount }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">
                  {{ t(`admin.supply.settlement.methods.${row.method}`) }}
                  <p class="mt-1 break-all font-mono text-muted-foreground">{{ row.reference }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-xs">{{ formatDate(row.paid_at) }}</TableCell>
                <TableCell class="max-w-56 px-4 py-3 text-xs">
                  <p class="break-words">{{ row.note }}</p>
                  <p class="mt-1 text-muted-foreground">{{ t('admin.supply.afterSale.operator', { id: row.admin_id, time: formatDate(row.created_at) }) }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-right">
                  <span v-if="row.reversed" class="text-xs text-muted-foreground">{{ t('admin.supply.settlement.reversed') }}</span>
                  <Button v-else-if="canReverse && !row.reverses_id" size="sm" variant="outline" @click="askReverse(row)">{{ t('admin.supply.settlement.reverse') }}</Button>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <ListPagination :page="paymentPages.page" :total-page="paymentPages.total_page" :total="paymentPages.total" @change-page="payments.changePage" />
      </template>
    </section>

    <Dialog v-model:open="payOpen">
      <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
        <DialogHeader>
          <DialogTitle>{{ t('admin.supply.settlement.payTitle', { name: selected?.supplier_name ?? '' }) }}</DialogTitle>
          <DialogDescription>{{ t('admin.supply.settlement.payHint') }}</DialogDescription>
        </DialogHeader>
        <form class="space-y-4" @submit.prevent="submitPay">
          <dl class="grid grid-cols-3 gap-2 rounded-md border border-border p-3 text-sm">
            <div><dt class="text-xs text-muted-foreground">{{ t('admin.supply.settlement.gross') }}</dt><dd class="tabular-nums">{{ due.gross }}</dd></div>
            <div><dt class="text-xs text-muted-foreground">{{ t('admin.supply.settlement.offset') }}</dt><dd class="tabular-nums">{{ due.offset }}</dd></div>
            <div><dt class="text-xs text-muted-foreground">{{ t('admin.supply.settlement.actual') }}</dt><dd class="font-semibold tabular-nums">{{ due.paid }}</dd></div>
          </dl>
          <p v-if="offsetOnly" class="text-sm text-muted-foreground">{{ t('admin.supply.settlement.offsetOnly') }}</p>
          <template v-else>
            <div>
              <span class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.settlement.method') }}</span>
              <Select v-model="form.method">
                <SelectTrigger class="w-full" :aria-label="t('admin.supply.settlement.method')"><SelectValue :placeholder="t('admin.supply.settlement.methodPlaceholder')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="method in PAYMENT_METHODS" :key="method" :value="method">{{ t(`admin.supply.settlement.methods.${method}`) }}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div>
              <label for="settlement-reference" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.settlement.reference') }}</label>
              <Input id="settlement-reference" v-model="form.reference" maxlength="128" />
            </div>
          </template>
          <div>
            <label for="settlement-paid-at" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.settlement.paidAt') }}</label>
            <Input id="settlement-paid-at" v-model="form.paidAt" type="datetime-local" />
          </div>
          <div>
            <label for="settlement-note" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.settlement.note') }}</label>
            <Textarea id="settlement-note" v-model="form.note" rows="2" maxlength="500" />
          </div>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" :disabled="paying" @click="payOpen = false">{{ t('admin.common.cancel') }}</Button>
            <Button type="submit" :disabled="paying || !canSubmitPay">{{ t('admin.supply.settlement.pay') }}</Button>
          </div>
        </form>
      </DialogScrollContent>
    </Dialog>

    <SupplyReasonDialog
      v-model:open="reverseOpen"
      destructive
      :title="t('admin.supply.settlement.reverseTitle', { id: reversing?.id ?? '' })"
      :description="t('admin.supply.settlement.reverseHint')"
      :run="reverse"
    />
  </div>
</template>
