<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { accountAfterSaleAPI, type AccountAfterSale, type AfterSaleStatus } from '@/api/accountAfterSale'
import ListPagination from '@/components/ListPagination.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import AfterSaleDialog from '@/components/admin/AfterSaleDialog.vue'
import DeliveryHolds from '@/components/admin/DeliveryHolds.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useListPage } from '@/composables/useListPage'
import { formatDate } from '@/utils/format'
import { afterSaleStatusClass } from '@/utils/supply'

const ALL = '__all__'
const STATUSES: AfterSaleStatus[] = ['open', 'replaced', 'refunded', 'rejected']

const { t } = useI18n()
const route = useRoute()
const view = ref<string | number>(route.query.view === 'holds' ? 'holds' : 'afterSales')
const filters = reactive({ status: route.query.id ? ALL : 'open', orderNo: '' })
const selectedId = ref<number | null>(Number(route.query.id) || null)

const { loading, items, pagination, fetchData, changePage, refresh } = useListPage<AccountAfterSale>({
  fetchFn: async (page) => {
    const response = await accountAfterSaleAPI.list({
      page,
      page_size: 20,
      status: filters.status === ALL ? undefined : filters.status,
      order_no: filters.orderNo.trim() || undefined,
    })
    return { items: (response.data.data as AccountAfterSale[]) ?? [], pagination: response.data.pagination }
  },
})
onMounted(() => fetchData())
</script>

<template>
  <div class="space-y-6">
    <div>
      <h1 class="text-2xl font-semibold">{{ t('admin.supply.afterSale.title') }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.supply.afterSale.subtitle') }}</p>
    </div>
    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <Tabs v-model="view">
        <TabsList>
          <TabsTrigger value="afterSales">{{ t('admin.supply.afterSale.one') }}</TabsTrigger>
          <TabsTrigger value="holds">{{ t('admin.supply.holds.title') }}</TabsTrigger>
        </TabsList>
      </Tabs>
      <DeliveryHolds v-if="view === 'holds'" />
      <template v-else>
        <div class="flex flex-wrap items-center gap-3">
          <Select v-model="filters.status" @update:model-value="fetchData()">
            <SelectTrigger class="h-9 w-40" :aria-label="t('admin.supply.status')"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem :value="ALL">{{ t('admin.supply.items.allStatuses') }}</SelectItem>
              <SelectItem v-for="status in STATUSES" :key="status" :value="status">{{ t(`admin.supply.afterSale.statuses.${status}`) }}</SelectItem>
            </SelectContent>
          </Select>
          <Input v-model="filters.orderNo" class="w-64" :placeholder="t('admin.supply.afterSale.order')" @change="fetchData()" />
        </div>
        <div class="overflow-x-auto">
          <Table class="min-w-[860px]">
            <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
              <TableRow>
                <TableHead class="px-4 py-3">ID</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.afterSale.order') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.item') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.afterSale.firstContactAt') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.reason') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.supply.status') }}</TableHead>
                <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.actions') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-if="loading">
                <TableCell :colspan="7" class="p-0"><TableSkeleton :columns="7" :rows="5" /></TableCell>
              </TableRow>
              <TableRow v-else-if="items.length === 0">
                <TableCell :colspan="7" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.afterSale.empty') }}</TableCell>
              </TableRow>
              <TableRow v-for="row in items" v-else :key="row.id">
                <TableCell class="px-4 py-3 text-xs">#{{ row.id }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">{{ row.order_no }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">
                  #{{ row.item.item_id }} <span class="font-mono">{{ row.item.login_account }}</span>
                  <p class="mt-1 text-muted-foreground">{{ row.item.supplier_name }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-xs">
                  {{ formatDate(row.first_contact_at) }}
                  <p class="mt-1" :class="row.in_warranty ? 'text-emerald-700 dark:text-emerald-300' : 'text-amber-700 dark:text-amber-300'">{{ t(row.in_warranty ? 'admin.supply.afterSale.inWarranty' : 'admin.supply.afterSale.outOfWarranty') }}</p>
                </TableCell>
                <TableCell class="max-w-60 truncate px-4 py-3 text-xs">{{ row.reason }}</TableCell>
                <TableCell class="px-4 py-3">
                  <span class="inline-flex whitespace-nowrap rounded-full border px-2 py-0.5 text-xs" :class="afterSaleStatusClass(row.status)">{{ t(`admin.supply.afterSale.statuses.${row.status}`) }}</span>
                  <p v-if="row.refund_kind" class="mt-1 text-xs text-muted-foreground">{{ t(`admin.supply.afterSale.refundKinds.${row.refund_kind}`) }}</p>
                </TableCell>
                <TableCell class="px-4 py-3 text-right">
                  <Button size="sm" variant="outline" @click="selectedId = row.id">{{ t(row.status === 'open' ? 'admin.supply.afterSale.handle' : 'admin.supply.items.detail') }}</Button>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <ListPagination :page="pagination.page" :total-page="pagination.total_page" :total="pagination.total" @change-page="changePage" />
      </template>
    </section>
    <AfterSaleDialog :after-sale-id="selectedId" @close="selectedId = null" @changed="refresh" />
  </div>
</template>
