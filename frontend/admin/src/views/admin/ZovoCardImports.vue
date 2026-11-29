<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type {
  AdminProduct,
  AdminProductSKU,
  ZovoCardBinding,
  ZovoCardBindingInput,
  ZovoCardConfig,
  ZovoCardConnectionCheck,
  ZovoCardJob,
  ZovoCardPlanCatalog,
} from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Dialog, DialogScrollContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import TableSkeleton from '@/components/TableSkeleton.vue'
import ListPagination from '@/components/ListPagination.vue'
import { getLocalizedText } from '@/utils/format'
import { formatCurrentLocaleSkuSpec } from '@/utils/sku'
import { confirmAction } from '@/utils/confirm'
import { notifySuccess } from '@/utils/notify'

const { t, locale } = useI18n()
const DEFAULT_REGION = '__default__'
const pageSizeOptions = [10, 20, 50]

const config = ref<ZovoCardConfig | null>(null)
const configForm = reactive({ base_url: '', api_key: '' })
const savingConfig = ref(false)
const testingConfig = ref(false)
const connectionCheck = ref<ZovoCardConnectionCheck | null>(null)
const catalog = ref<ZovoCardPlanCatalog | null>(null)

const products = ref<AdminProduct[]>([])
const bindings = ref<ZovoCardBinding[]>([])
const bindingsLoading = ref(true)
const bindingPage = reactive({ page: 1, page_size: 20, total: 0, total_page: 1 })
const jobs = ref<ZovoCardJob[]>([])
const jobsLoading = ref(true)
const jobPage = reactive({ page: 1, page_size: 20, total: 0, total_page: 1 })
const retryingId = ref<number | null>(null)

const bindingDialogOpen = ref(false)
const editingBindingId = ref<number | null>(null)
const bindingSkus = ref<AdminProductSKU[]>([])
const savingBinding = ref(false)
const emptyBindingForm = (): ZovoCardBindingInput & { region: string } => ({
  product_id: 0,
  sku_id: 0,
  plan: '',
  payment_country: '',
  region: DEFAULT_REGION,
  auto_replenish: false,
  low_stock_threshold: 5,
  target_stock: 20,
  max_per_run: 20,
  daily_limit: 50,
})
const bindingForm = reactive(emptyBindingForm())

const actionDialogOpen = ref(false)
const actionMode = ref<'sync' | 'issue'>('sync')
const actionBinding = ref<ZovoCardBinding | null>(null)
const actionAmount = ref(10)
const runningAction = ref(false)

const plans = computed(() => catalog.value?.plans ?? [])
const regions = computed(() => catalog.value?.payment_regions ?? [])
const productById = computed(() => new Map(products.value.map((item) => [Number(item.id), item])))

const planLabel = (key: string) => plans.value.find((plan) => plan.key === key)?.label || key
const formatUSD = (minor: number) => `$${(Number(minor || 0) / 100).toFixed(2)}`
const formatTime = (raw?: string) => (raw ? new Date(raw).toLocaleString() : '-')

const skuLabel = (sku: AdminProductSKU | undefined, skuId: number) => {
  if (!sku) return `#${skuId}`
  const spec = formatCurrentLocaleSkuSpec(sku.spec_values, locale.value)
  return [sku.sku_code, spec].filter(Boolean).join(' · ') || `#${skuId}`
}

const targetLabel = (productId: number, skuId: number) => {
  const product = productById.value.get(productId)
  const name = product ? getLocalizedText(product.title || {}) : ''
  const sku = product?.skus?.find((item) => Number(item.id) === skuId)
  return `#${productId} ${name} / ${skuLabel(sku, skuId)}`
}

const estimatedFee = computed(() => {
  const plan = plans.value.find((item) => item.key === actionBinding.value?.plan)
  return plan ? formatUSD(plan.service_fee_usd_minor * Math.max(0, actionAmount.value)) : '-'
})

const loadConfig = async () => {
  const response = await adminAPI.getZovoCardConfig()
  config.value = response.data.data as ZovoCardConfig
  configForm.base_url = config.value.base_url
  configForm.api_key = ''
  if (config.value.has_api_key) {
    await loadPlans()
  }
}

const loadPlans = async () => {
  try {
    const response = await adminAPI.getZovoCardPlans()
    catalog.value = response.data.data as ZovoCardPlanCatalog
  } catch {
    catalog.value = null
  }
}

const loadProducts = async () => {
  const rows: AdminProduct[] = []
  let page = 1
  let totalPage = 1
  do {
    const response = await adminAPI.getProducts({ page, page_size: 100, fulfillment_type: 'auto' })
    rows.push(...((response.data.data as AdminProduct[]) || []))
    totalPage = Number(response.data?.pagination?.total_page || 1)
    page += 1
  } while (page <= totalPage && page <= 20)
  products.value = rows.filter((item) => item.fulfillment_type === 'auto')
}

const loadBindings = async (page = bindingPage.page) => {
  bindingsLoading.value = true
  try {
    const response = await adminAPI.getZovoCardBindings({ page, page_size: bindingPage.page_size })
    bindings.value = (response.data.data as ZovoCardBinding[]) || []
    Object.assign(bindingPage, response.data.pagination || {}, { page })
  } finally {
    bindingsLoading.value = false
  }
}

const loadJobs = async (page = jobPage.page) => {
  jobsLoading.value = true
  try {
    const response = await adminAPI.getZovoCardJobs({ page, page_size: jobPage.page_size })
    jobs.value = (response.data.data as ZovoCardJob[]) || []
    Object.assign(jobPage, response.data.pagination || {}, { page })
  } finally {
    jobsLoading.value = false
  }
}

const refreshLists = () => Promise.all([loadBindings(), loadJobs()])

const handleSaveConfig = async () => {
  savingConfig.value = true
  try {
    await adminAPI.saveZovoCardConfig({ base_url: configForm.base_url, api_key: configForm.api_key })
    notifySuccess()
    await loadConfig()
  } finally {
    savingConfig.value = false
  }
}

const handleTestConfig = async () => {
  testingConfig.value = true
  connectionCheck.value = null
  try {
    const response = await adminAPI.testZovoCardConfig()
    connectionCheck.value = response.data.data as ZovoCardConnectionCheck
    notifySuccess(t('admin.zovocard.config.testSuccess'))
    await loadPlans()
  } finally {
    testingConfig.value = false
  }
}

const loadBindingSkus = async (productId: number) => {
  bindingSkus.value = []
  if (!productId) return
  const response = await adminAPI.getProduct(productId)
  const product = response.data.data as AdminProduct
  bindingSkus.value = (product.skus || []).filter((sku) => sku.is_active)
  if (bindingSkus.value.length === 1 && !bindingForm.sku_id) {
    bindingForm.sku_id = Number(bindingSkus.value[0]!.id)
  }
}

const openCreateBinding = () => {
  editingBindingId.value = null
  Object.assign(bindingForm, emptyBindingForm())
  bindingSkus.value = []
  bindingDialogOpen.value = true
}

const openEditBinding = (binding: ZovoCardBinding) => {
  editingBindingId.value = binding.id
  Object.assign(bindingForm, { ...binding, region: binding.payment_country || DEFAULT_REGION })
  bindingDialogOpen.value = true
}

const handleProductChange = async (value: unknown) => {
  bindingForm.product_id = Number(value)
  bindingForm.sku_id = 0
  await loadBindingSkus(bindingForm.product_id)
}

const handleSaveBinding = async () => {
  savingBinding.value = true
  const { region, ...rest } = bindingForm
  const payload: ZovoCardBindingInput = {
    ...rest,
    payment_country: region === DEFAULT_REGION ? '' : region,
    low_stock_threshold: Number(rest.low_stock_threshold),
    target_stock: Number(rest.target_stock),
    max_per_run: Number(rest.max_per_run),
    daily_limit: Number(rest.daily_limit),
  }
  try {
    if (editingBindingId.value) {
      await adminAPI.updateZovoCardBinding(editingBindingId.value, payload)
    } else {
      await adminAPI.createZovoCardBinding(payload)
    }
    bindingDialogOpen.value = false
    notifySuccess()
    await loadBindings()
  } finally {
    savingBinding.value = false
  }
}

const handleDeleteBinding = async (binding: ZovoCardBinding) => {
  const confirmed = await confirmAction({
    description: t('admin.zovocard.bindings.deleteConfirm', { target: targetLabel(binding.product_id, binding.sku_id) }),
    confirmText: t('admin.common.delete'),
    variant: 'destructive',
  })
  if (!confirmed) return
  await adminAPI.deleteZovoCardBinding(binding.id)
  notifySuccess()
  await loadBindings()
}

const openAction = (binding: ZovoCardBinding, mode: 'sync' | 'issue') => {
  actionBinding.value = binding
  actionMode.value = mode
  actionAmount.value = mode === 'sync' ? 100 : 10
  actionDialogOpen.value = true
}

const handleRunAction = async () => {
  const binding = actionBinding.value
  if (!binding) return
  const amount = Math.floor(Number(actionAmount.value))
  if (actionMode.value === 'issue') {
    const confirmed = await confirmAction({
      description: t('admin.zovocard.action.issueConfirm', { count: amount, plan: planLabel(binding.plan), fee: estimatedFee.value }),
      confirmText: t('admin.zovocard.action.issue'),
    })
    if (!confirmed) return
  }
  runningAction.value = true
  try {
    const response = actionMode.value === 'sync'
      ? await adminAPI.syncZovoCardBinding(binding.id, { limit: amount })
      : await adminAPI.issueZovoCardBinding(binding.id, { count: amount })
    const job = response.data.data as ZovoCardJob
    actionDialogOpen.value = false
    notifySuccess(t('admin.zovocard.action.done', { imported: job.imported, skipped: job.skipped }))
  } finally {
    runningAction.value = false
    await refreshLists()
  }
}

const handleRetryJob = async (job: ZovoCardJob) => {
  retryingId.value = job.id
  try {
    const response = await adminAPI.retryZovoCardJob(job.id)
    const retried = response.data.data as ZovoCardJob
    notifySuccess(t('admin.zovocard.action.done', { imported: retried.imported, skipped: retried.skipped }))
  } finally {
    retryingId.value = null
    await refreshLists()
  }
}

const statusClass = (status: string) => {
  switch (status) {
    case 'succeeded':
      return 'text-emerald-700 border-emerald-200 bg-emerald-50'
    case 'uncertain':
      return 'text-amber-700 border-amber-200 bg-amber-50'
    case 'failed':
      return 'text-destructive border-destructive/30 bg-destructive/5'
    default:
      return 'text-muted-foreground border-border bg-muted/30'
  }
}

onMounted(async () => {
  await Promise.all([loadConfig(), loadProducts(), refreshLists()])
})
</script>

<template>
  <div class="space-y-6">
    <div>
      <h1 class="text-2xl font-semibold">{{ t('admin.zovocard.title') }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.zovocard.subtitle') }}</p>
    </div>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <h2 class="text-lg font-medium">{{ t('admin.zovocard.config.title') }}</h2>
      <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
        <div>
          <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.config.baseUrl') }}</label>
          <Input v-model="configForm.base_url" placeholder="https://zovocard.com" />
        </div>
        <div>
          <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.config.apiKey') }}</label>
          <Input
            v-model="configForm.api_key"
            type="password"
            autocomplete="off"
            :placeholder="config?.has_api_key ? t('admin.zovocard.config.apiKeyKeep', { hint: config.api_key_hint }) : 'sk_...'"
          />
        </div>
      </div>
      <p class="text-xs text-muted-foreground">{{ t('admin.zovocard.config.whitelistHint') }}</p>
      <div class="flex flex-wrap items-center gap-2">
        <Button :disabled="savingConfig" @click="handleSaveConfig">{{ t('admin.common.save') }}</Button>
        <Button variant="outline" :disabled="testingConfig || !config?.has_api_key" @click="handleTestConfig">
          {{ testingConfig ? t('admin.zovocard.config.testing') : t('admin.zovocard.config.test') }}
        </Button>
        <span v-if="connectionCheck" class="text-sm text-muted-foreground">
          {{ t('admin.zovocard.config.testResult', {
            plans: connectionCheck.plan_count,
            balance: connectionCheck.balance?.spendable_balance || connectionCheck.balance?.balance || '-',
          }) }}
        </span>
      </div>
    </section>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 class="text-lg font-medium">{{ t('admin.zovocard.bindings.title') }}</h2>
          <p class="text-xs text-muted-foreground">{{ t('admin.zovocard.bindings.hint') }}</p>
        </div>
        <Button class="w-full sm:w-auto" :disabled="!config?.has_api_key" @click="openCreateBinding">
          {{ t('admin.zovocard.bindings.create') }}
        </Button>
      </div>
      <div class="overflow-x-auto">
        <Table class="min-w-[960px]">
          <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.bindings.target') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.bindings.plan') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.bindings.available') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.bindings.autoRule') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.zovocard.actions') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-if="bindingsLoading">
              <TableCell :colspan="5" class="p-0"><TableSkeleton :columns="5" :rows="3" /></TableCell>
            </TableRow>
            <TableRow v-else-if="bindings.length === 0">
              <TableCell :colspan="5" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.zovocard.bindings.empty') }}</TableCell>
            </TableRow>
            <TableRow v-for="binding in bindings" :key="binding.id">
              <TableCell class="px-4 py-3 text-sm">{{ targetLabel(binding.product_id, binding.sku_id) }}</TableCell>
              <TableCell class="px-4 py-3 text-sm">
                {{ planLabel(binding.plan) }}
                <span v-if="binding.payment_country" class="ml-1 text-xs text-muted-foreground">{{ binding.payment_country }}</span>
              </TableCell>
              <TableCell class="px-4 py-3 text-sm font-medium">{{ binding.available_stock }}</TableCell>
              <TableCell class="px-4 py-3 text-xs text-muted-foreground">
                <template v-if="binding.auto_replenish">
                  {{ t('admin.zovocard.bindings.autoRuleText', {
                    threshold: binding.low_stock_threshold,
                    target: binding.target_stock,
                    perRun: binding.max_per_run,
                    daily: binding.daily_limit,
                  }) }}
                </template>
                <template v-else>{{ t('admin.zovocard.bindings.autoOff') }}</template>
              </TableCell>
              <TableCell class="px-4 py-3 text-right">
                <div class="flex flex-wrap justify-end gap-2">
                  <Button size="sm" variant="outline" @click="openAction(binding, 'sync')">{{ t('admin.zovocard.action.sync') }}</Button>
                  <Button size="sm" variant="outline" @click="openAction(binding, 'issue')">{{ t('admin.zovocard.action.issue') }}</Button>
                  <Button size="sm" variant="outline" @click="openEditBinding(binding)">{{ t('admin.common.edit') }}</Button>
                  <Button size="sm" variant="destructive" @click="handleDeleteBinding(binding)">{{ t('admin.common.delete') }}</Button>
                </div>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <ListPagination
        :page="bindingPage.page"
        :total-page="bindingPage.total_page"
        :total="bindingPage.total"
        :page-size="bindingPage.page_size"
        :page-size-options="pageSizeOptions"
        @change-page="loadBindings"
        @change-page-size="(size: number) => { bindingPage.page_size = size; loadBindings(1) }"
      />
    </section>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div>
        <h2 class="text-lg font-medium">{{ t('admin.zovocard.jobs.title') }}</h2>
        <p class="text-xs text-muted-foreground">{{ t('admin.zovocard.jobs.hint') }}</p>
      </div>
      <div class="overflow-x-auto">
        <Table class="min-w-[1000px]">
          <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="px-4 py-3">ID</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.jobs.time') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.bindings.target') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.jobs.kind') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.jobs.status') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.jobs.counts') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.zovocard.jobs.fee') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.zovocard.actions') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-if="jobsLoading">
              <TableCell :colspan="8" class="p-0"><TableSkeleton :columns="8" :rows="3" /></TableCell>
            </TableRow>
            <TableRow v-else-if="jobs.length === 0">
              <TableCell :colspan="8" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.zovocard.jobs.empty') }}</TableCell>
            </TableRow>
            <TableRow v-for="job in jobs" :key="job.id">
              <TableCell class="px-4 py-3 text-xs">#{{ job.id }}</TableCell>
              <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatTime(job.created_at) }}</TableCell>
              <TableCell class="px-4 py-3 text-xs">
                {{ targetLabel(job.product_id, job.sku_id) }}
                <div class="text-muted-foreground">{{ planLabel(job.plan) }}</div>
              </TableCell>
              <TableCell class="px-4 py-3 text-xs">
                {{ t(`admin.zovocard.jobs.kinds.${job.kind}`) }} · {{ t(`admin.zovocard.jobs.triggers.${job.trigger}`) }}
              </TableCell>
              <TableCell class="px-4 py-3 text-xs">
                <span class="inline-flex rounded-full border px-2 py-0.5" :class="statusClass(job.status)">
                  {{ t(`admin.zovocard.jobs.statuses.${job.status}`) }}
                </span>
                <div v-if="job.error_message" class="mt-1 max-w-xs break-words text-muted-foreground">{{ job.error_message }}</div>
              </TableCell>
              <TableCell class="px-4 py-3 text-xs">
                {{ t('admin.zovocard.jobs.countsText', { requested: job.requested, imported: job.imported, skipped: job.skipped }) }}
              </TableCell>
              <TableCell class="px-4 py-3 text-xs">{{ formatUSD(job.fee_minor) }}</TableCell>
              <TableCell class="px-4 py-3 text-right">
                <Button
                  v-if="job.kind === 'issue' && job.status === 'uncertain'"
                  size="sm"
                  variant="outline"
                  :disabled="retryingId === job.id"
                  @click="handleRetryJob(job)"
                >
                  {{ t('admin.zovocard.jobs.retry') }}
                </Button>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <ListPagination
        :page="jobPage.page"
        :total-page="jobPage.total_page"
        :total="jobPage.total"
        :page-size="jobPage.page_size"
        :page-size-options="pageSizeOptions"
        @change-page="loadJobs"
        @change-page-size="(size: number) => { jobPage.page_size = size; loadJobs(1) }"
      />
    </section>

    <Dialog v-model:open="bindingDialogOpen">
      <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-2xl p-4 sm:p-6" @interact-outside="(e: Event) => e.preventDefault()">
        <DialogHeader>
          <DialogTitle>{{ editingBindingId ? t('admin.zovocard.bindings.editTitle') : t('admin.zovocard.bindings.create') }}</DialogTitle>
        </DialogHeader>
        <form class="space-y-4" @submit.prevent="handleSaveBinding">
          <div v-if="!editingBindingId" class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.bindings.product') }}</label>
              <Select :model-value="bindingForm.product_id ? String(bindingForm.product_id) : ''" @update:model-value="handleProductChange">
                <SelectTrigger class="h-9 w-full"><SelectValue :placeholder="t('admin.zovocard.bindings.productPlaceholder')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="product in products" :key="product.id" :value="String(product.id)">
                    #{{ product.id }} {{ getLocalizedText(product.title || {}) }}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">SKU</label>
              <Select
                :model-value="bindingForm.sku_id ? String(bindingForm.sku_id) : ''"
                :disabled="bindingSkus.length === 0"
                @update:model-value="(value: unknown) => { bindingForm.sku_id = Number(value) }"
              >
                <SelectTrigger class="h-9 w-full"><SelectValue :placeholder="t('admin.zovocard.bindings.skuPlaceholder')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="sku in bindingSkus" :key="sku.id" :value="String(sku.id)">{{ skuLabel(sku, Number(sku.id)) }}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
          <p v-else class="text-sm text-muted-foreground">{{ targetLabel(bindingForm.product_id, bindingForm.sku_id) }}</p>

          <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.bindings.plan') }}</label>
              <Select v-model="bindingForm.plan">
                <SelectTrigger class="h-9 w-full"><SelectValue :placeholder="t('admin.zovocard.bindings.planPlaceholder')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="plan in plans" :key="plan.key" :value="plan.key" :disabled="!plan.enabled">
                    {{ plan.label }} ({{ plan.key }}) · {{ t('admin.zovocard.bindings.fee', { fee: formatUSD(plan.service_fee_usd_minor) }) }}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.bindings.region') }}</label>
              <Select v-model="bindingForm.region">
                <SelectTrigger class="h-9 w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem :value="DEFAULT_REGION">{{ t('admin.zovocard.bindings.regionDefault') }}</SelectItem>
                  <SelectItem v-for="region in regions" :key="region.country" :value="region.country">
                    {{ region.country }} · {{ region.currency }}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div class="flex items-start gap-3 rounded-md border border-border p-3">
            <Switch id="zovocard-auto-replenish" v-model="bindingForm.auto_replenish" class="mt-0.5" />
            <label for="zovocard-auto-replenish" class="text-sm">
              {{ t('admin.zovocard.bindings.autoReplenish') }}
              <span class="block text-xs text-muted-foreground">{{ t('admin.zovocard.bindings.autoReplenishHint') }}</span>
            </label>
          </div>
          <div v-if="bindingForm.auto_replenish" class="grid grid-cols-2 gap-4 md:grid-cols-4">
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.bindings.threshold') }}</label>
              <Input v-model.number="bindingForm.low_stock_threshold" type="number" min="0" />
            </div>
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.bindings.targetStock') }}</label>
              <Input v-model.number="bindingForm.target_stock" type="number" min="1" max="2000" />
            </div>
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.bindings.perRun') }}</label>
              <Input v-model.number="bindingForm.max_per_run" type="number" min="1" max="200" />
            </div>
            <div>
              <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.bindings.daily') }}</label>
              <Input v-model.number="bindingForm.daily_limit" type="number" min="1" />
            </div>
          </div>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" @click="bindingDialogOpen = false">{{ t('admin.common.cancel') }}</Button>
            <Button type="submit" :disabled="savingBinding || !bindingForm.plan || !bindingForm.sku_id">{{ t('admin.common.save') }}</Button>
          </div>
        </form>
      </DialogScrollContent>
    </Dialog>

    <Dialog v-model:open="actionDialogOpen">
      <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
        <DialogHeader>
          <DialogTitle>{{ actionMode === 'sync' ? t('admin.zovocard.action.sync') : t('admin.zovocard.action.issue') }}</DialogTitle>
        </DialogHeader>
        <form v-if="actionBinding" class="space-y-4" @submit.prevent="handleRunAction">
          <p class="text-sm text-muted-foreground">
            {{ targetLabel(actionBinding.product_id, actionBinding.sku_id) }} · {{ planLabel(actionBinding.plan) }}
          </p>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ actionMode === 'sync' ? t('admin.zovocard.action.syncLimit') : t('admin.zovocard.action.issueCount') }}
            </label>
            <Input v-model.number="actionAmount" type="number" min="1" :max="actionMode === 'sync' ? 1000 : 200" />
          </div>
          <p class="text-xs text-muted-foreground">
            {{ actionMode === 'sync' ? t('admin.zovocard.action.syncHint') : t('admin.zovocard.action.issueHint', { fee: estimatedFee }) }}
          </p>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" @click="actionDialogOpen = false">{{ t('admin.common.cancel') }}</Button>
            <Button type="submit" :disabled="runningAction || actionAmount < 1">
              {{ runningAction ? t('admin.zovocard.action.running') : t('admin.common.confirm') }}
            </Button>
          </div>
        </form>
      </DialogScrollContent>
    </Dialog>
  </div>
</template>
