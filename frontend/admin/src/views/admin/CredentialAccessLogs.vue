<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { supplyAPI, type CredentialAccessLog } from '@/api/supply'
import ListPagination from '@/components/ListPagination.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useListPage } from '@/composables/useListPage'
import { formatDate } from '@/utils/format'

const { t } = useI18n()
const itemId = ref('')
const { loading, items, pagination, fetchData, changePage } = useListPage<CredentialAccessLog>({
  fetchFn: async (page) => {
    const response = await supplyAPI.accessLogs({ page, page_size: 20, item_id: Number(itemId.value) || undefined })
    return { items: (response.data.data as CredentialAccessLog[]) ?? [], pagination: response.data.pagination }
  },
})

onMounted(() => fetchData())
</script>

<template>
  <div class="space-y-6">
    <div>
      <h1 class="text-2xl font-semibold">{{ t('admin.supply.accessLogs.title') }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.supply.accessLogs.subtitle') }}</p>
    </div>
    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <Input v-model="itemId" type="number" min="1" class="w-44" :placeholder="t('admin.supply.accessLogs.itemId')" @change="fetchData()" />
      <div class="overflow-x-auto">
        <Table class="min-w-[760px]">
          <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="px-4 py-3">{{ t('admin.supply.accessLogs.time') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.accessLogs.admin') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.item') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.reason') }}</TableHead>
              <TableHead class="px-4 py-3">IP</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-if="loading">
              <TableCell :colspan="5" class="p-0"><TableSkeleton :columns="5" :rows="5" /></TableCell>
            </TableRow>
            <TableRow v-else-if="items.length === 0">
              <TableCell :colspan="5" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.accessLogs.empty') }}</TableCell>
            </TableRow>
            <TableRow v-for="log in items" v-else :key="log.id">
              <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatDate(log.created_at) }}</TableCell>
              <TableCell class="px-4 py-3 text-sm">{{ log.admin_username }}</TableCell>
              <TableCell class="px-4 py-3 text-sm">#{{ log.item_id }}</TableCell>
              <TableCell class="px-4 py-3 text-sm">{{ log.reason }}</TableCell>
              <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ log.client_ip }}</TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <ListPagination :page="pagination.page" :total-page="pagination.total_page" :total="pagination.total" @change-page="changePage" />
    </section>
  </div>
</template>
