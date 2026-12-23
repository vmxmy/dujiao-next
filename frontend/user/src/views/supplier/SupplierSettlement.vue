<template>
  <div class="space-y-5">
    <ResellerSectionHeader :title="t('supplierConsole.nav.settlement')" :description="t('supplierConsole.settlement.description')" />

    <Alert v-if="error" variant="destructive"><AlertDescription>{{ error }}</AlertDescription></Alert>
    <ResellerPageState v-if="!balance && !error" loading :title="t('resellerConsole.common.loading')" />

    <template v-if="balance">
      <dl class="grid grid-cols-1 gap-3 sm:grid-cols-3">
        <div v-for="entry in summary" :key="entry.key" class="rounded-2xl border bg-card p-4">
          <dt class="text-sm text-muted-foreground">{{ t(`supplierConsole.settlement.${entry.key}`) }}</dt>
          <dd class="mt-1 text-xl font-semibold tabular-nums">{{ entry.value }}</dd>
        </div>
      </dl>

      <section class="space-y-3">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h2 class="text-base font-semibold">{{ t('supplierConsole.settlement.payables') }}</h2>
          <Select v-model="status" @update:model-value="loadPayables(1)">
            <SelectTrigger class="w-40" :aria-label="t('supplierConsole.fields.status')"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem :value="ALL">{{ t('supplierConsole.items.allStatuses') }}</SelectItem>
              <SelectItem v-for="value in SUPPLIER_PAYABLE_STATUSES" :key="value" :value="value">{{ t(`supplierConsole.settlement.statuses.${value}`) }}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <ResellerPageState v-if="payables.length === 0" :title="t('supplierConsole.settlement.noPayables')" :icon="ReceiptText" />
        <template v-else>
          <div class="grid gap-3 lg:grid-cols-2">
            <ResellerRecordCard v-for="row in payables" :key="row.id">
              <template #header>
                <span class="min-w-0 break-all font-mono text-xs text-foreground">#{{ row.item_id }} {{ row.login_account }}</span>
                <ResellerStatusBadge :label="t(`supplierConsole.settlement.statuses.${row.status}`)" :tone="SUPPLIER_PAYABLE_TONES[row.status]" />
              </template>
              <div class="col-span-2">
                <dt class="text-muted-foreground">{{ t('supplierConsole.fields.spec') }}</dt>
                <dd class="mt-0.5">{{ productLabel(row) }}</dd>
              </div>
              <div>
                <dt class="text-muted-foreground">{{ t('supplierConsole.settlement.amount') }}</dt>
                <dd class="mt-0.5 tabular-nums">{{ row.amount }}</dd>
              </div>
              <div>
                <dt class="text-muted-foreground">{{ t('supplierConsole.settlement.createdAt') }}</dt>
                <dd class="mt-0.5">{{ formatResellerConsoleDate(row.created_at) }}</dd>
              </div>
              <div v-if="row.cause" class="col-span-2">
                <dt class="text-muted-foreground">{{ t('supplierConsole.fields.reason') }}</dt>
                <dd class="mt-0.5 break-words">{{ [t(`supplierConsole.settlement.causes.${row.cause}`), row.reason].filter(Boolean).join('：') }}</dd>
              </div>
            </ResellerRecordCard>
          </div>
          <PaginationNav compact :current-page="payablePage" :total-pages="payablePages" :loading="loading" @change-page="loadPayables" />
        </template>
      </section>

      <section class="space-y-3">
        <h2 class="text-base font-semibold">{{ t('supplierConsole.settlement.payments') }}</h2>
        <ResellerPageState v-if="payments.length === 0" :title="t('supplierConsole.settlement.noPayments')" :icon="ReceiptText" />
        <template v-else>
          <div class="grid gap-3 lg:grid-cols-2">
            <ResellerRecordCard v-for="row in payments" :key="row.id">
              <template #header>
                <span class="text-sm font-semibold tabular-nums text-foreground">{{ row.paid_amount }}</span>
                <ResellerStatusBadge
                  :label="t(`supplierConsole.settlement.${row.reverses_id ? 'reversal' : row.reversed ? 'reversed' : 'paidDone'}`)"
                  :tone="row.reverses_id || row.reversed ? 'warning' : 'success'"
                />
              </template>
              <div>
                <dt class="text-muted-foreground">{{ t('supplierConsole.settlement.gross') }}</dt>
                <dd class="mt-0.5 tabular-nums">{{ row.gross_amount }}</dd>
              </div>
              <div>
                <dt class="text-muted-foreground">{{ t('supplierConsole.settlement.offset') }}</dt>
                <dd class="mt-0.5 tabular-nums">{{ row.offset_amount }}</dd>
              </div>
              <div>
                <dt class="text-muted-foreground">{{ t('supplierConsole.settlement.method') }}</dt>
                <dd class="mt-0.5 break-all">{{ [t(`supplierConsole.settlement.methods.${row.method}`), row.reference].filter(Boolean).join(' · ') }}</dd>
              </div>
              <div>
                <dt class="text-muted-foreground">{{ t('supplierConsole.settlement.paidAt') }}</dt>
                <dd class="mt-0.5">{{ formatResellerConsoleDate(row.paid_at) }}</dd>
              </div>
            </ResellerRecordCard>
          </div>
          <PaginationNav compact :current-page="paymentPage" :total-pages="paymentPages" :loading="loading" @change-page="loadPayments" />
        </template>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ReceiptText } from 'lucide-vue-next'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { supplierAPI, type SupplierBalance, type SupplierPayable, type SupplierPayment } from '../../api/supplier'
import PaginationNav from '../../components/PaginationNav.vue'
import ResellerPageState from '../../components/reseller-console/ResellerPageState.vue'
import ResellerRecordCard from '../../components/reseller-console/ResellerRecordCard.vue'
import ResellerSectionHeader from '../../components/reseller-console/ResellerSectionHeader.vue'
import ResellerStatusBadge from '../../components/reseller-console/ResellerStatusBadge.vue'
import { useSupplierText } from '../../composables/supplier/useSupplierText'
import { formatResellerConsoleDate } from '../../utils/resellerConsole'
import { SUPPLIER_PAYABLE_STATUSES, SUPPLIER_PAYABLE_TONES } from '../../utils/supplierConsole'

const ALL = '__all__'
const PAGE_SIZE = 20
const { t } = useI18n()
const { productLabel } = useSupplierText()

const balance = ref<SupplierBalance | null>(null)
const status = ref(ALL)
const payables = ref<SupplierPayable[]>([])
const payablePage = ref(1)
const payablePages = ref(1)
const payments = ref<SupplierPayment[]>([])
const paymentPage = ref(1)
const paymentPages = ref(1)
const loading = ref(false)
const error = ref('')

const summary = computed(() => [
  { key: 'payable', value: balance.value?.payable },
  { key: 'debt', value: balance.value?.debt },
  { key: 'paid', value: balance.value?.paid },
])

const guarded = async (run: () => Promise<void>) => {
  loading.value = true
  error.value = ''
  try {
    await run()
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t('common.api.requestFailed')
  } finally {
    loading.value = false
  }
}

const loadPayables = (target: number) =>
  guarded(async () => {
    const response = await supplierAPI.payables({ page: target, page_size: PAGE_SIZE, status: status.value === ALL ? undefined : status.value })
    payables.value = response.data.data ?? []
    payablePage.value = target
    payablePages.value = response.data.pagination?.total_page ?? 1
  })
const loadPayments = (target: number) =>
  guarded(async () => {
    const response = await supplierAPI.payments({ page: target, page_size: PAGE_SIZE })
    payments.value = response.data.data ?? []
    paymentPage.value = target
    paymentPages.value = response.data.pagination?.total_page ?? 1
  })

onMounted(async () => {
  await guarded(async () => {
    balance.value = (await supplierAPI.balance()).data.data as SupplierBalance
  })
  if (error.value) return
  await loadPayables(1)
  await loadPayments(1)
})
</script>
