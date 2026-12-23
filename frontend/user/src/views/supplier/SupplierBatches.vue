<template>
  <div class="space-y-5">
    <ResellerSectionHeader :title="t('supplierConsole.nav.batches')" :description="t('supplierConsole.batches.description')" />
    <Alert v-if="error" variant="destructive"><AlertDescription>{{ error }}</AlertDescription></Alert>
    <ResellerPageState v-if="loading && batches.length === 0" loading :title="t('resellerConsole.common.loading')" />
    <ResellerPageState v-else-if="batches.length === 0" :title="t('supplierConsole.batches.empty')" :icon="Layers" />
    <template v-else>
      <div class="space-y-3">
        <ResellerRecordCard v-for="batch in batches" :key="batch.id">
          <template #header>
            <div>
              <p class="text-sm font-bold">{{ t('supplierConsole.batch') }} #{{ batch.id }}</p>
              <p class="mt-1 text-xs text-muted-foreground">
                {{ productLabel(batch) }} · {{ t(`supplierConsole.submit.${batch.source}`) }} · {{ formatResellerConsoleDate(batch.created_at) }}
              </p>
            </div>
            <Button variant="outline" size="sm" as-child>
              <RouterLink :to="{ path: '/supplier', query: { batch_id: batch.id } }">{{ t('supplierConsole.batches.view', { count: batch.item_count }) }}</RouterLink>
            </Button>
          </template>
          <div class="col-span-2 flex flex-wrap gap-2">
            <template v-for="status in SUPPLIER_ITEM_STATUSES" :key="status">
              <ResellerStatusBadge v-if="batch.status_counts?.[status]" :tone="supplierStatusTone({ status, sale_status: '' })">
                {{ t(`supplierConsole.statuses.${status}`) }} {{ batch.status_counts[status] }}
              </ResellerStatusBadge>
            </template>
          </div>
        </ResellerRecordCard>
      </div>
      <PaginationNav compact :current-page="page" :total-pages="totalPages" :loading="loading" @change-page="load" />
    </template>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Layers } from 'lucide-vue-next'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { supplierAPI, type SupplierBatch } from '../../api/supplier'
import PaginationNav from '../../components/PaginationNav.vue'
import ResellerPageState from '../../components/reseller-console/ResellerPageState.vue'
import ResellerRecordCard from '../../components/reseller-console/ResellerRecordCard.vue'
import ResellerSectionHeader from '../../components/reseller-console/ResellerSectionHeader.vue'
import ResellerStatusBadge from '../../components/reseller-console/ResellerStatusBadge.vue'
import { useSupplierText } from '../../composables/supplier/useSupplierText'
import { formatResellerConsoleDate } from '../../utils/resellerConsole'
import { SUPPLIER_ITEM_STATUSES, supplierStatusTone } from '../../utils/supplierConsole'

const { t } = useI18n()
const { productLabel } = useSupplierText()
const batches = ref<SupplierBatch[]>([])
const page = ref(1)
const totalPages = ref(1)
const loading = ref(true)
const error = ref('')

const load = async (target: number) => {
  loading.value = true
  error.value = ''
  try {
    const response = await supplierAPI.batches({ page: target, page_size: 20 })
    batches.value = response.data.data ?? []
    page.value = target
    totalPages.value = response.data.pagination?.total_page ?? 1
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t('common.api.requestFailed')
  } finally {
    loading.value = false
  }
}

onMounted(() => load(1))
</script>
