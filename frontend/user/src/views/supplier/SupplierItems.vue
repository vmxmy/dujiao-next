<template>
  <div class="space-y-5">
    <ResellerSectionHeader :title="t('supplierConsole.nav.items')" :description="t('supplierConsole.items.description')">
      <template #actions>
        <Button as-child><RouterLink to="/supplier/submit">{{ t('supplierConsole.nav.submit') }}</RouterLink></Button>
      </template>
    </ResellerSectionHeader>

    <div class="flex flex-wrap items-center gap-3">
      <Select v-model="status" @update:model-value="load(1)">
        <SelectTrigger class="w-44" :aria-label="t('supplierConsole.fields.status')"><SelectValue /></SelectTrigger>
        <SelectContent>
          <SelectItem :value="ALL">{{ t('supplierConsole.items.allStatuses') }}</SelectItem>
          <SelectItem v-for="value in SUPPLIER_ITEM_STATUSES" :key="value" :value="value">{{ t(`supplierConsole.statuses.${value}`) }}</SelectItem>
          <SelectItem v-for="value in SUPPLIER_SALE_STATUSES" :key="value" :value="SALE_PREFIX + value">{{ t(`supplierConsole.saleStatuses.${value}`) }}</SelectItem>
        </SelectContent>
      </Select>
      <Button v-if="batchId" variant="outline" size="sm" as-child>
        <RouterLink to="/supplier">{{ t('supplierConsole.batch') }} #{{ batchId }}<X class="h-3.5 w-3.5" :aria-label="t('supplierConsole.items.clearBatch')" /></RouterLink>
      </Button>
    </div>

    <Alert v-if="error" variant="destructive"><AlertDescription>{{ error }}</AlertDescription></Alert>
    <ResellerPageState v-if="loading && items.length === 0" loading :title="t('resellerConsole.common.loading')" />
    <ResellerPageState v-else-if="items.length === 0" :title="t('supplierConsole.items.empty')" :icon="ListChecks" />
    <template v-else>
      <ResellerDataTable class="hidden lg:block">
        <TableHeader>
          <TableRow class="bg-muted/50">
            <TableHead class="px-4">ID</TableHead>
            <TableHead class="px-4">{{ t('supplierConsole.fields.login_account') }}</TableHead>
            <TableHead class="px-4">{{ t('supplierConsole.fields.spec') }}</TableHead>
            <TableHead class="px-4 text-right">{{ t('supplierConsole.fields.supply_price') }}</TableHead>
            <TableHead class="px-4">{{ t('supplierConsole.fields.status') }}</TableHead>
            <TableHead class="px-4">{{ t('supplierConsole.fields.created_at') }}</TableHead>
            <TableHead class="px-4"></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="item in items" :key="item.id">
            <TableCell class="px-4 py-3 text-xs">#{{ item.id }}</TableCell>
            <TableCell class="px-4 py-3 font-mono text-xs">{{ item.masked_fields.login_account }}</TableCell>
            <TableCell class="px-4 py-3 text-xs">{{ productLabel(item) }}</TableCell>
            <TableCell class="px-4 py-3 text-right text-xs tabular-nums">{{ item.supply_price }}</TableCell>
            <TableCell class="px-4 py-3">
              <ResellerStatusBadge :label="t(supplierStatusKey(item))" :tone="supplierStatusTone(item)" />
              <p v-if="item.status_reason" class="mt-1 max-w-[16rem] break-words text-xs text-muted-foreground">{{ reasonText(item.status_reason) }}</p>
              <p v-else-if="item.delist_requested_at && item.sale_status !== 'sold'" class="mt-1 text-xs text-warning">{{ t('supplierConsole.items.delistRequested') }}</p>
            </TableCell>
            <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatResellerConsoleDate(item.created_at) }}</TableCell>
            <TableCell class="px-4 py-3 text-right">
              <Button variant="outline" size="sm" as-child><RouterLink :to="`/supplier/items/${item.id}`">{{ t('supplierConsole.items.detail') }}</RouterLink></Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </ResellerDataTable>

      <div class="space-y-3 lg:hidden">
        <RouterLink v-for="item in items" :key="item.id" :to="`/supplier/items/${item.id}`" class="block">
          <ResellerRecordCard>
            <template #header>
              <span class="min-w-0 break-all font-mono text-xs text-foreground">{{ item.masked_fields.login_account }}</span>
              <ResellerStatusBadge :label="t(supplierStatusKey(item))" :tone="supplierStatusTone(item)" />
            </template>
            <div class="col-span-2">
              <dt class="text-muted-foreground">{{ t('supplierConsole.fields.spec') }}</dt>
              <dd class="mt-0.5">{{ productLabel(item) }}</dd>
            </div>
            <div v-if="item.status_reason" class="col-span-2">
              <dt class="text-muted-foreground">{{ t('supplierConsole.fields.reason') }}</dt>
              <dd class="mt-0.5 break-words">{{ reasonText(item.status_reason) }}</dd>
            </div>
            <div>
              <dt class="text-muted-foreground">{{ t('supplierConsole.fields.supply_price') }}</dt>
              <dd class="mt-0.5 tabular-nums">{{ item.supply_price }}</dd>
            </div>
            <div>
              <dt class="text-muted-foreground">{{ t('supplierConsole.fields.created_at') }}</dt>
              <dd class="mt-0.5">{{ formatResellerConsoleDate(item.created_at) }}</dd>
            </div>
          </ResellerRecordCard>
        </RouterLink>
      </div>
      <PaginationNav compact :current-page="page" :total-pages="totalPages" :loading="loading" @change-page="load" />
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { ListChecks, X } from 'lucide-vue-next'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { supplierAPI, type SupplierItem } from '../../api/supplier'
import PaginationNav from '../../components/PaginationNav.vue'
import ResellerDataTable from '../../components/reseller-console/ResellerDataTable.vue'
import ResellerPageState from '../../components/reseller-console/ResellerPageState.vue'
import ResellerRecordCard from '../../components/reseller-console/ResellerRecordCard.vue'
import ResellerSectionHeader from '../../components/reseller-console/ResellerSectionHeader.vue'
import ResellerStatusBadge from '../../components/reseller-console/ResellerStatusBadge.vue'
import { useSupplierText } from '../../composables/supplier/useSupplierText'
import { formatResellerConsoleDate } from '../../utils/resellerConsole'
import { SUPPLIER_ITEM_STATUSES, SUPPLIER_SALE_STATUSES, supplierStatusKey, supplierStatusTone } from '../../utils/supplierConsole'

const ALL = '__all__'
const SALE_PREFIX = 'sale:'
const { t } = useI18n()
const route = useRoute()
const { productLabel, reasonText } = useSupplierText()

const status = ref(ALL)
const batchId = computed(() => Number(route.query.batch_id) || 0)
const items = ref<SupplierItem[]>([])
const page = ref(1)
const totalPages = ref(1)
const loading = ref(true)
const error = ref('')

const load = async (target: number) => {
  loading.value = true
  error.value = ''
  const saleStatus = status.value.startsWith(SALE_PREFIX) ? status.value.slice(SALE_PREFIX.length) : undefined
  try {
    const response = await supplierAPI.items({
      page: target,
      page_size: 20,
      batch_id: batchId.value || undefined,
      status: status.value === ALL || saleStatus ? undefined : status.value,
      sale_status: saleStatus,
    })
    items.value = response.data.data ?? []
    page.value = target
    totalPages.value = response.data.pagination?.total_page ?? 1
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t('common.api.requestFailed')
  } finally {
    loading.value = false
  }
}

watch(batchId, () => load(1), { immediate: true })
</script>
