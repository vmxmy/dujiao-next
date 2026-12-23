<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { supplyAPI, type SupplyBatch, type SupplyDelistResult, type SupplyItem, type SupplyItemStatus, type SupplyPublishResult, type SupplySpec, type SupplySupplier } from '@/api/supply'
import ListPagination from '@/components/ListPagination.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import SupplyEntryDialog from '@/components/admin/SupplyEntryDialog.vue'
import SupplyItemDialog from '@/components/admin/SupplyItemDialog.vue'
import SupplyReasonDialog from '@/components/admin/SupplyReasonDialog.vue'
import ViolationDialog from '@/components/admin/ViolationDialog.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useListPage } from '@/composables/useListPage'
import { useAdminAuthStore } from '@/stores/auth'
import { formatDate, getLocalizedText } from '@/utils/format'
import { notifyError, notifySuccess } from '@/utils/notify'
import { formatCurrentLocaleSkuSpec } from '@/utils/sku'
import { maskedByKey, SUPPLY_SALE_STATUSES, supplyItemStatusClass, supplyItemStatusKey, supplyReasonText, supplyStatusClass } from '@/utils/supply'

const ALL = '__all__'
const DELIST_REQUESTED = 'delist_requested'
const SALE_PREFIX = 'sale:'
const STATUSES: SupplyItemStatus[] = ['pending', 'approved', 'rejected', 'withdrawn', 'delisted']

const { t, locale } = useI18n()
const route = useRoute()
const authStore = useAdminAuthStore()
const canManage = computed(() => authStore.hasPermission('GET:/admin/supply/batches'))

const view = ref<'items' | 'batches'>('items')
const filters = reactive({ supplier: String(route.query.supplier_id ?? ALL), batchId: '', status: ALL })
const suppliers = ref<SupplySupplier[]>([])
const specs = ref<SupplySpec[]>([])

const supplierParam = () => (filters.supplier === ALL ? undefined : Number(filters.supplier))

/** 勾选的待上架成品号；只有升级前已通过的号需要手动上架。 */
const selectedIds = ref<number[]>([])
const publishing = ref(false)
const toggleSelected = (id: number, value: boolean | 'indeterminate') => {
  selectedIds.value = value === true ? [...selectedIds.value, id] : selectedIds.value.filter((entry) => entry !== id)
}

const itemList = useListPage<SupplyItem>({
  fetchFn: async (page) => {
    const saleStatus = filters.status.startsWith(SALE_PREFIX) ? filters.status.slice(SALE_PREFIX.length) : undefined
    const response = await supplyAPI.items({
      page,
      page_size: 20,
      supplier_id: supplierParam(),
      batch_id: Number(filters.batchId) || undefined,
      status: filters.status === ALL || filters.status === DELIST_REQUESTED || saleStatus ? undefined : filters.status,
      sale_status: saleStatus,
      delist_requested: filters.status === DELIST_REQUESTED || undefined,
    })
    selectedIds.value = []
    return { items: (response.data.data as SupplyItem[]) ?? [], pagination: response.data.pagination }
  },
})
const batchList = useListPage<SupplyBatch>({
  fetchFn: async (page) => {
    const response = await supplyAPI.batches({ page, page_size: 20, supplier_id: supplierParam() })
    return { items: (response.data.data as SupplyBatch[]) ?? [], pagination: response.data.pagination }
  },
})
const { loading: itemsLoading, items, pagination: itemsPagination } = itemList
const { loading: batchesLoading, items: batches, pagination: batchesPagination } = batchList

const reload = () => (view.value === 'items' ? itemList.fetchData() : batchList.fetchData())
const refreshCurrent = () => (view.value === 'items' ? itemList.refresh() : batchList.refresh())
const switchView = (next: string | number) => {
  view.value = next as 'items' | 'batches'
  void reload()
}
const openBatch = (batch: SupplyBatch) => {
  Object.assign(filters, { batchId: String(batch.id), status: ALL })
  switchView('items')
}

const unlistedIds = computed(() => items.value.filter((item) => item.sale_status === 'unlisted').map((item) => item.id))
const toggleAll = (value: boolean | 'indeterminate') => {
  selectedIds.value = value === true ? unlistedIds.value : []
}
const publishSelected = async () => {
  publishing.value = true
  try {
    const result = (await supplyAPI.publishItems(selectedIds.value)).data.data as SupplyPublishResult
    if (result.published > 0) notifySuccess(t('admin.supply.items.published', { count: result.published }))
    if (result.failures.length > 0) {
      notifyError(result.failures.map((failure) => `#${failure.id} ${failure.message}`).join('\n'))
    }
    itemList.refresh()
  } catch {
    // 请求层已提示错误，保留勾选
  } finally {
    publishing.value = false
  }
}

const selectedId = ref<number | null>(Number(route.query.item_id) || null)
const entryOpen = ref(false)
const delistOpen = ref(false)
const delistingBatch = ref<SupplyBatch | null>(null)
const askDelist = (batch: SupplyBatch) => {
  delistingBatch.value = batch
  delistOpen.value = true
}
const delistBatch = async (reason: string) => {
  const response = await supplyAPI.delistBatch(delistingBatch.value!.id, reason)
  const result = response.data.data as SupplyDelistResult
  notifySuccess(t('admin.supply.delistResult', { ...result }))
  batchList.refresh()
}

const canMarkViolation = computed(() => authStore.hasPermission('POST:/admin/supply/batches/:id/violation'))
const violatingBatchId = ref<number | null>(null)
const violationTarget = computed(() => (violatingBatchId.value ? { scope: 'batch' as const, id: violatingBatchId.value } : null))

const unsoldCount = (batch: SupplyBatch) => (batch.status_counts?.pending ?? 0) + (batch.status_counts?.approved ?? 0)
const productLabel = (row: SupplyItem | SupplyBatch) =>
  [getLocalizedText(row.product_title), formatCurrentLocaleSkuSpec(row.sku_spec_values ?? undefined, locale.value)].filter(Boolean).join(' / ')

onMounted(async () => {
  void reload()
  if (!canManage.value) return
  const [supplierResponse, specResponse] = await Promise.all([supplyAPI.suppliers({ page: 1, page_size: 200 }), supplyAPI.specs()])
  suppliers.value = (supplierResponse.data.data as SupplySupplier[]) ?? []
  specs.value = (specResponse.data.data as SupplySpec[]) ?? []
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
      <div>
        <h1 class="text-2xl font-semibold">{{ t('admin.supply.items.title') }}</h1>
        <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.supply.items.subtitle') }}</p>
      </div>
      <Button v-if="canManage" class="shrink-0" @click="entryOpen = true">{{ t('admin.supply.entry.title') }}</Button>
    </div>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div class="flex flex-wrap items-center gap-3">
        <Tabs v-if="canManage" :model-value="view" @update:model-value="switchView">
          <TabsList>
            <TabsTrigger value="items">{{ t('admin.supply.item') }}</TabsTrigger>
            <TabsTrigger value="batches">{{ t('admin.supply.batch') }}</TabsTrigger>
          </TabsList>
        </Tabs>
        <Select v-if="canManage" v-model="filters.supplier" @update:model-value="reload">
          <SelectTrigger class="h-9 w-44" :aria-label="t('admin.supply.supplier')"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem :value="ALL">{{ t('admin.supply.items.allSuppliers') }}</SelectItem>
            <SelectItem v-for="supplier in suppliers" :key="supplier.id" :value="String(supplier.id)">{{ supplier.name }}</SelectItem>
          </SelectContent>
        </Select>
        <template v-if="view === 'items'">
          <Select v-model="filters.status" @update:model-value="reload">
            <SelectTrigger class="h-9 w-40" :aria-label="t('admin.supply.status')"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem :value="ALL">{{ t('admin.supply.items.allStatuses') }}</SelectItem>
              <SelectItem v-for="status in STATUSES" :key="status" :value="status">{{ t(`admin.supply.statuses.${status}`) }}</SelectItem>
              <SelectItem v-for="status in SUPPLY_SALE_STATUSES" :key="status" :value="SALE_PREFIX + status">{{ t(`admin.supply.saleStatuses.${status}`) }}</SelectItem>
              <SelectItem :value="DELIST_REQUESTED">{{ t('admin.supply.items.delistRequested') }}</SelectItem>
            </SelectContent>
          </Select>
          <Input v-model="filters.batchId" type="number" min="1" class="w-32" :placeholder="t('admin.supply.items.batchId')" @change="reload" />
          <Button v-if="canManage && selectedIds.length > 0" size="sm" :disabled="publishing" @click="publishSelected">{{ t('admin.supply.items.publish', { count: selectedIds.length }) }}</Button>
        </template>
      </div>

      <template v-if="view === 'items'">
        <div class="overflow-x-auto">
          <Table class="min-w-[920px]">
            <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
              <TableRow>
                <TableHead v-if="canManage" class="w-10 px-4 py-3">
                  <Checkbox
                    v-if="unlistedIds.length > 0"
                    :aria-label="t('admin.supply.items.selectUnlisted')"
                    :model-value="selectedIds.length === unlistedIds.length"
                    @update:model-value="toggleAll"
                  />
                </TableHead>
                <TableHead class="px-4 py-3">ID</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.items.account') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.spec') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.supplier') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.fields.supply_price') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.status') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.createdAt') }}</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.actions') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-if="itemsLoading">
                <TableCell :colspan="9" class="p-0"><TableSkeleton :columns="9" :rows="5" /></TableCell>
              </TableRow>
              <TableRow v-else-if="items.length === 0">
                <TableCell :colspan="9" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.items.empty') }}</TableCell>
              </TableRow>
              <TableRow v-for="item in items" v-else :key="item.id">
                <TableCell v-if="canManage" class="w-10 px-4 py-3">
                  <Checkbox
                    v-if="item.sale_status === 'unlisted'"
                    :aria-label="`#${item.id}`"
                    :model-value="selectedIds.includes(item.id)"
                    @update:model-value="(value) => toggleSelected(item.id, value)"
                  />
                </TableCell>
                <TableCell class="px-4 py-3 text-xs">#{{ item.id }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">
                  <span class="font-mono">{{ maskedByKey(item.masked_fields, 'login_account') }}</span>
                  <p class="mt-1 text-muted-foreground">{{ t('admin.supply.items.expires', { date: maskedByKey(item.masked_fields, 'subscription_expires_at') }) }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-sm">{{ productLabel(item) }}</TableCell>
                <TableCell class="px-4 py-3 text-sm">
                  {{ item.supplier_name }}
                  <p class="text-xs text-muted-foreground">{{ t('admin.supply.batch') }} #{{ item.batch_id }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-sm tabular-nums">{{ item.supply_price }}</TableCell>
                <TableCell class="px-4 py-3">
                  <span class="inline-flex whitespace-nowrap rounded-full border px-2 py-0.5 text-xs" :class="supplyItemStatusClass(item)">{{ t(supplyItemStatusKey(item)) }}</span>
                  <p v-if="item.status === 'delisted' && item.status_reason" class="mt-1 max-w-56 break-words text-xs text-muted-foreground">{{ supplyReasonText(item.status_reason, t) }}</p>
                  <p v-if="item.violation" class="mt-1 text-xs text-destructive">{{ t('admin.supply.violation.marked', { kind: t(`admin.supply.violation.kinds.${item.violation.kind}`) }) }}</p>
                  <p v-if="item.delivery_status === 'replaced' || item.refund_kind" class="mt-1 text-xs text-muted-foreground">{{ item.refund_kind ? t(`admin.supply.afterSale.refundKinds.${item.refund_kind}`) : t('admin.supply.afterSale.deliveryStatuses.replaced') }}</p>
                  <p v-if="item.delist_requested_at && item.sale_status !== 'sold'" class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ t('admin.supply.items.delistRequested') }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatDate(item.created_at) }}</TableCell>
                <TableCell class="px-4 py-3 text-right">
                  <Button size="sm" variant="outline" @click="selectedId = item.id">{{ t(item.status === 'pending' && canManage ? 'admin.supply.review.title' : 'admin.supply.items.detail') }}</Button>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <ListPagination :page="itemsPagination.page" :total-page="itemsPagination.total_page" :total="itemsPagination.total" @change-page="itemList.changePage" />
      </template>

      <template v-else>
        <div class="overflow-x-auto">
          <Table class="min-w-[820px]">
            <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
              <TableRow>
                <TableHead class="px-4 py-3">ID</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.supplier') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.spec') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.batches.counts') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.createdAt') }}</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.actions') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-if="batchesLoading">
                <TableCell :colspan="6" class="p-0"><TableSkeleton :columns="6" :rows="5" /></TableCell>
              </TableRow>
              <TableRow v-else-if="batches.length === 0">
                <TableCell :colspan="6" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.batches.empty') }}</TableCell>
              </TableRow>
              <TableRow v-for="batch in batches" v-else :key="batch.id">
                <TableCell class="px-4 py-3 text-xs">
                  #{{ batch.id }}
                  <p class="text-muted-foreground">{{ t(`admin.supply.sources.${batch.source}`) }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-sm">{{ batch.supplier_name }}</TableCell>
                <TableCell class="px-4 py-3 text-sm">{{ productLabel(batch) }}</TableCell>
                <TableCell class="px-4 py-3">
                  <div class="flex flex-wrap gap-1">
                    <template v-for="status in STATUSES" :key="status">
                      <span v-if="batch.status_counts?.[status]" class="inline-flex rounded-full border px-2 py-0.5 text-xs" :class="supplyStatusClass(status)">
                        {{ t(`admin.supply.statuses.${status}`) }} {{ batch.status_counts[status] }}
                      </span>
                    </template>
                  </div>
                </TableCell>
                <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatDate(batch.created_at) }}</TableCell>
                <TableCell class="px-4 py-3">
                  <div class="flex justify-end gap-2">
                    <Button size="sm" variant="outline" @click="openBatch(batch)">{{ t('admin.supply.suppliers.viewItems') }}</Button>
                    <Button v-if="canMarkViolation" size="sm" variant="outline" @click="violatingBatchId = batch.id">{{ t('admin.supply.violation.mark') }}</Button>
                    <Button size="sm" variant="destructive" :disabled="unsoldCount(batch) === 0" @click="askDelist(batch)">{{ t('admin.supply.batches.delist') }}</Button>
                  </div>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <ListPagination :page="batchesPagination.page" :total-page="batchesPagination.total_page" :total="batchesPagination.total" @change-page="batchList.changePage" />
      </template>
    </section>

    <SupplyItemDialog :item-id="selectedId" @close="selectedId = null" @changed="refreshCurrent" />
    <ViolationDialog :target="violationTarget" @close="violatingBatchId = null" @marked="batchList.refresh" />
    <SupplyEntryDialog v-if="canManage" v-model:open="entryOpen" :specs="specs" @submitted="refreshCurrent" />
    <SupplyReasonDialog
      v-model:open="delistOpen"
      destructive
      :title="t('admin.supply.batches.delistTitle', { id: delistingBatch?.id ?? '' })"
      :description="t('admin.supply.batches.delistHint', { count: delistingBatch ? unsoldCount(delistingBatch) : 0 })"
      :run="delistBatch"
    />
  </div>
</template>
