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
  ZovoCardReconcileView,
} from '@/api/types'
import { Button, type ButtonVariants } from '@/components/ui/button'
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
import { notifyError, notifyInfo, notifySuccess } from '@/utils/notify'
import { disableResultText, type DisableResult, type DisableResultText } from '@/utils/zovocardDisable'
import { bindingHealth, checkAmount, type AutoRestock, type StockLevel } from '@/utils/zovocardBinding'
import {
  isValidCurrency,
  minorToRateInput,
  minorToUnit,
  permitReasonText,
  planCostReason,
  rateInputToMinor,
} from '@/utils/zovocardReconcile'

const { t, te, locale } = useI18n()
const DEFAULT_REGION = '__default__'
const DEFAULT_CHECKOUT_CURRENCY = 'PHP'
const pageSizeOptions = [10, 20, 50]

const config = ref<ZovoCardConfig | null>(null)
const configForm = reactive({ base_url: '', api_key: '', checkout_currency: DEFAULT_CHECKOUT_CURRENCY, rate: '' })
const savingConfig = ref(false)
const configEditing = ref(false)
const configReady = ref(false)
const configTouched = reactive({ currency: false, rate: false })
const testingConfig = ref(false)
const connectionCheck = ref<ZovoCardConnectionCheck | null>(null)
const catalog = ref<ZovoCardPlanCatalog | null>(null)
const reconcile = ref<ZovoCardReconcileView | null>(null)
const reconcileLoading = ref(true)
const reconcileRunning = ref(false)

const products = ref<AdminProduct[]>([])
const bindings = ref<ZovoCardBinding[]>([])
const bindingsLoading = ref(true)
const bindingPage = reactive({ page: 1, page_size: 20, total: 0, total_page: 1 })
const jobs = ref<ZovoCardJob[]>([])
const jobsLoading = ref(true)
const jobPage = reactive({ page: 1, page_size: 20, total: 0, total_page: 1 })
const retryingId = ref<number | null>(null)
const deletingId = ref<number | null>(null)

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

type ActionMode = 'sync' | 'issue' | 'disable'
interface ActionModeSpec {
  title: string
  amountLabel: string
  hint: string
  max: (binding: ZovoCardBinding) => number
  initial: number
  submitVariant: ButtonVariants['variant']
}
const actionModes: Record<ActionMode, ActionModeSpec> = {
  sync: {
    title: 'admin.zovocard.action.sync',
    amountLabel: 'admin.zovocard.action.syncLimit',
    hint: 'admin.zovocard.action.syncHint',
    max: () => 1000,
    initial: 100,
    submitVariant: 'default',
  },
  issue: {
    title: 'admin.zovocard.action.issue',
    amountLabel: 'admin.zovocard.action.issueCount',
    hint: 'admin.zovocard.action.issueHint',
    max: () => 200,
    initial: 10,
    submitVariant: 'default',
  },
  disable: {
    title: 'admin.zovocard.action.disable',
    amountLabel: 'admin.zovocard.action.disableCount',
    hint: 'admin.zovocard.action.disableHint',
    max: (binding) => Math.min(100, binding.available_stock),
    initial: 1,
    submitVariant: 'destructive',
  },
}
const notifyByTone: Record<DisableResultText['tone'], (message: string) => void> = {
  success: notifySuccess,
  warning: notifyInfo,
  error: notifyError,
}

const actionDialogOpen = ref(false)
const actionMode = ref<ActionMode>('sync')
const actionBinding = ref<ZovoCardBinding | null>(null)
const actionAmount = ref(10)
const runningAction = ref(false)
const actionSpec = computed(() => actionModes[actionMode.value])
const amountCheck = computed(() =>
  actionBinding.value ? checkAmount(actionAmount.value, actionSpec.value.max(actionBinding.value)) : null,
)

const plans = computed(() => catalog.value?.plans ?? [])
const regions = computed(() => catalog.value?.payment_regions ?? [])
const productById = computed(() => new Map(products.value.map((item) => [Number(item.id), item])))

const planLabel = (key: string) => plans.value.find((plan) => plan.key === key)?.label || key
const formatUSD = (minor: number) => `$${(Number(minor || 0) / 100).toFixed(2)}`
const formatTime = (raw?: string | null) => (raw ? new Date(raw).toLocaleString() : '-')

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

const reconcileState = computed(() => reconcile.value?.state ?? null)
const planRows = computed(() =>
  (reconcileState.value?.plans ?? []).map((plan) => ({ plan, costReason: planCostReason(plan) })),
)
const permitText = computed(() => {
  const permit = reconcile.value?.restock_permit
  return permit ? permitReasonText(permit.allowed, permit.reason) : null
})
const permitAllowed = computed(() => reconcile.value?.restock_permit.allowed ?? null)
const healthOf = (binding: ZovoCardBinding) => bindingHealth(binding, permitAllowed.value)
const bindingRows = computed(() => bindings.value.map((binding) => ({ binding, health: healthOf(binding) })))
const stockStatus: Record<StockLevel, string> = { empty: 'failed', low: 'uncertain', ok: '' }
const autoStatus = computed<Record<AutoRestock, string>>(() => ({ on: permitAllowed.value ? 'succeeded' : '', paused: 'uncertain', off: '' }))
const isShort = computed(() => (reconcileState.value?.spendable_minor ?? 0) < (reconcileState.value?.liability_minor ?? 0))
const reconcileCounts = computed(() => {
  const state = reconcileState.value
  if (!state) return []
  return [
    { key: 'held', value: state.held_count },
    { key: 'withdrawn', value: state.withdrawn_count },
    { key: 'soldDead', value: state.sold_dead_count, warn: state.sold_dead_count > 0 },
    { key: 'soldUnredeemed', value: state.sold_unredeemed_count },
    { key: 'missing', value: state.missing_count, warn: state.missing_count > 0 },
    { key: 'unverified', value: state.unverified_count, warn: state.unverified_count > 0 },
    { key: 'unlinked', value: state.unlinked_count },
  ]
})
const formatPrice = (price: { currency: string; amount_minor: number } | null) =>
  price ? `${price.currency} ${minorToUnit(price.amount_minor)}` : '-'
const formatU = (minor: number) => `${minorToUnit(minor)} U`
const deadStatusLabel = (status: string) => (te(`admin.zovocard.reconcile.dead.statuses.${status}`) ? t(`admin.zovocard.reconcile.dead.statuses.${status}`) : status)

const rateMinor = computed(() => rateInputToMinor(configForm.rate))
const currencyInvalid = computed(() => !isValidCurrency(configForm.checkout_currency.trim().toUpperCase()))
const configValid = computed(() => !currencyInvalid.value && rateMinor.value !== null)
const showCurrencyError = computed(() => configTouched.currency && currencyInvalid.value)
const showRateError = computed(() => configTouched.rate && rateMinor.value === null)
const configStatus = computed(() => {
  if (!config.value) return null
  if (!config.value.has_api_key) return { key: 'statusMissing', tone: 'failed' }
  if (!config.value.checkout_currency || config.value.checkout_minor_per_u <= 0) return { key: 'statusRateMissing', tone: 'uncertain' }
  return { key: 'statusSaved', tone: 'succeeded' }
})
const configComplete = computed(() => configStatus.value?.key === 'statusSaved')
const configOpen = computed(() => configEditing.value || (configReady.value && !configComplete.value))
const rateCurrency = computed(() => configForm.checkout_currency.trim().toUpperCase() || DEFAULT_CHECKOUT_CURRENCY)

const estimatedFee = computed(() => {
  const plan = plans.value.find((item) => item.key === actionBinding.value?.plan)
  const check = amountCheck.value
  return plan && check?.ok ? formatUSD(plan.service_fee_usd_minor * check.value) : '-'
})

const fillConfigForm = (saved: ZovoCardConfig) => {
  configForm.base_url = saved.base_url
  configForm.api_key = ''
  configForm.checkout_currency = saved.checkout_currency || DEFAULT_CHECKOUT_CURRENCY
  configForm.rate = minorToRateInput(saved.checkout_minor_per_u)
  Object.assign(configTouched, { currency: false, rate: false })
}

const cancelConfigEdit = () => {
  if (config.value) fillConfigForm(config.value)
  configEditing.value = false
}

const loadConfig = async () => {
  try {
    const response = await adminAPI.getZovoCardConfig()
    config.value = response.data.data as ZovoCardConfig
    fillConfigForm(config.value)
    if (config.value.has_api_key) {
      await loadPlans()
    }
  } finally {
    configReady.value = true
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

const loadReconcile = async () => {
  reconcileLoading.value = true
  try {
    const response = await adminAPI.getZovoCardReconcile()
    reconcile.value = response.data.data as ZovoCardReconcileView
  } finally {
    reconcileLoading.value = false
  }
}

const handleRunReconcile = async () => {
  reconcileRunning.value = true
  try {
    const response = await adminAPI.runZovoCardReconcile()
    reconcile.value = response.data.data as ZovoCardReconcileView
    notifySuccess(t('admin.zovocard.reconcile.done'))
  } finally {
    reconcileRunning.value = false
  }
}

const refreshLists = () => Promise.all([loadBindings(), loadJobs()])

const handleSaveConfig = async () => {
  savingConfig.value = true
  try {
    await adminAPI.saveZovoCardConfig({
      base_url: configForm.base_url,
      api_key: configForm.api_key,
      checkout_currency: configForm.checkout_currency.trim().toUpperCase(),
      checkout_minor_per_u: rateMinor.value ?? 0,
    })
    notifySuccess()
    await Promise.all([loadConfig(), loadReconcile()])
    configEditing.value = false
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
  deletingId.value = binding.id
  try {
    await adminAPI.deleteZovoCardBinding(binding.id)
    notifySuccess()
    await loadBindings()
  } finally {
    deletingId.value = null
  }
}

const openAction = (binding: ZovoCardBinding, mode: ActionMode) => {
  actionBinding.value = binding
  actionMode.value = mode
  actionAmount.value = actionModes[mode].initial
  actionDialogOpen.value = true
}

const runDisable = async (binding: ZovoCardBinding, count: number) => {
  const confirmed = await confirmAction({
    description: t('admin.zovocard.action.disableConfirm', { count, plan: planLabel(binding.plan) }),
    confirmText: t('admin.zovocard.action.disable'),
    variant: 'destructive',
  })
  if (!confirmed) return
  runningAction.value = true
  try {
    const response = await adminAPI.disableZovoCardStock(binding.id, { count })
    const text = disableResultText(response.data.data as DisableResult)
    actionDialogOpen.value = false
    notifyByTone[text.tone](t(`admin.zovocard.action.disableResult.${text.key}`, text.params))
  } finally {
    runningAction.value = false
    await Promise.all([refreshLists(), loadReconcile()])
  }
}

const handleRunAction = async () => {
  const binding = actionBinding.value
  const check = amountCheck.value
  if (!binding || !check?.ok) return
  const amount = check.value
  if (actionMode.value === 'disable') {
    await runDisable(binding, amount)
    return
  }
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
      return 'text-emerald-700 border-emerald-200 bg-emerald-50 dark:text-emerald-300 dark:border-emerald-900/60 dark:bg-emerald-950/30'
    case 'uncertain':
      return 'text-amber-700 border-amber-200 bg-amber-50 dark:text-amber-300 dark:border-amber-900/40 dark:bg-amber-950/20'
    case 'failed':
      return 'text-destructive border-destructive/30 bg-destructive/5 dark:text-red-300 dark:border-red-900/60 dark:bg-red-950/30'
    default:
      return 'text-muted-foreground border-border bg-muted/30'
  }
}

onMounted(async () => {
  await Promise.all([loadConfig(), loadProducts(), refreshLists(), loadReconcile()])
})
</script>

<template>
  <div class="space-y-6">
    <div>
      <h1 class="text-2xl font-semibold">{{ t('admin.zovocard.title') }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.zovocard.subtitle') }}</p>
    </div>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div class="flex flex-wrap items-center gap-2">
        <h2 class="text-lg font-medium">{{ t('admin.zovocard.config.title') }}</h2>
        <span v-if="configStatus" class="inline-flex rounded-full border px-2 py-0.5 text-xs" :class="statusClass(configStatus.tone)">
          {{ t(`admin.zovocard.config.${configStatus.key}`) }}
        </span>
      </div>
      <p v-if="config && !configOpen" class="text-sm text-muted-foreground">
        {{ t('admin.zovocard.config.summary', {
          hint: config.api_key_hint,
          rate: minorToRateInput(config.checkout_minor_per_u),
          currency: config.checkout_currency,
        }) }}
      </p>
      <template v-if="configOpen">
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
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.config.checkoutCurrency') }}</label>
            <Input
              v-model="configForm.checkout_currency"
              maxlength="3"
              class="uppercase"
              :placeholder="DEFAULT_CHECKOUT_CURRENCY"
              :aria-invalid="showCurrencyError"
              aria-describedby="zovocard-currency-error"
              @blur="configTouched.currency = true"
            />
            <p v-if="showCurrencyError" id="zovocard-currency-error" class="mt-1 text-xs text-destructive">{{ t('admin.zovocard.config.currencyInvalid') }}</p>
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.zovocard.config.rateLabel', { currency: rateCurrency }) }}</label>
            <Input
              v-model="configForm.rate"
              inputmode="decimal"
              :placeholder="t('admin.zovocard.config.ratePlaceholder')"
              :aria-invalid="showRateError"
              aria-describedby="zovocard-rate-error"
              @blur="configTouched.rate = true"
            />
            <p v-if="showRateError" id="zovocard-rate-error" class="mt-1 text-xs text-destructive">{{ t('admin.zovocard.config.rateInvalid') }}</p>
          </div>
        </div>
        <p class="text-xs text-muted-foreground">{{ t('admin.zovocard.config.rateHint', { currency: rateCurrency }) }}</p>
        <p class="text-xs text-muted-foreground">{{ t('admin.zovocard.config.whitelistHint') }}</p>
      </template>
      <div class="flex flex-wrap items-center gap-2">
        <template v-if="configOpen">
          <Button :disabled="savingConfig || !configValid" @click="handleSaveConfig">
            {{ savingConfig ? t('admin.zovocard.saving') : t('admin.common.save') }}
          </Button>
          <Button v-if="configComplete" variant="outline" :disabled="savingConfig" @click="cancelConfigEdit">{{ t('admin.common.cancel') }}</Button>
        </template>
        <Button v-else-if="config" variant="outline" @click="configEditing = true">{{ t('admin.common.edit') }}</Button>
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
        <div class="flex shrink-0 flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
          <span v-if="config && !config.has_api_key" class="whitespace-nowrap text-xs text-muted-foreground">{{ t('admin.zovocard.config.needKey') }}</span>
          <Button class="w-full sm:w-auto" :disabled="!config?.has_api_key" @click="openCreateBinding">
            {{ t('admin.zovocard.bindings.create') }}
          </Button>
        </div>
      </div>
      <div class="overflow-x-auto">
        <Table class="min-w-[960px]">
          <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="whitespace-nowrap px-4 py-3">{{ t('admin.zovocard.bindings.target') }}</TableHead>
              <TableHead class="whitespace-nowrap px-4 py-3">{{ t('admin.zovocard.bindings.plan') }}</TableHead>
              <TableHead class="whitespace-nowrap px-4 py-3">{{ t('admin.zovocard.bindings.available') }}</TableHead>
              <TableHead class="whitespace-nowrap px-4 py-3">{{ t('admin.zovocard.bindings.autoRule') }}</TableHead>
              <TableHead class="whitespace-nowrap px-4 py-3 text-right">{{ t('admin.zovocard.actions') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-if="bindingsLoading">
              <TableCell :colspan="5" class="p-0"><TableSkeleton :columns="5" :rows="3" /></TableCell>
            </TableRow>
            <TableRow v-else-if="bindings.length === 0">
              <TableCell :colspan="5" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.zovocard.bindings.empty') }}</TableCell>
            </TableRow>
            <TableRow v-for="{ binding, health } in bindingRows" :key="binding.id">
              <TableCell class="px-4 py-3 text-sm">{{ targetLabel(binding.product_id, binding.sku_id) }}</TableCell>
              <TableCell class="whitespace-nowrap px-4 py-3 text-sm">
                {{ planLabel(binding.plan) }}
                <span v-if="binding.payment_country" class="ml-1 text-xs text-muted-foreground">{{ binding.payment_country }}</span>
              </TableCell>
              <TableCell class="px-4 py-3 text-sm">
                <div class="flex items-center gap-2 whitespace-nowrap">
                  <span class="font-medium tabular-nums">{{ binding.available_stock }}</span>
                  <span v-if="health.stock !== 'ok'" class="inline-flex rounded-full border px-2 py-0.5 text-xs" :class="statusClass(stockStatus[health.stock])">
                    {{ t(`admin.zovocard.bindings.stockStates.${health.stock}`) }}
                  </span>
                </div>
              </TableCell>
              <TableCell class="px-4 py-3 text-xs">
                <span class="inline-flex rounded-full border px-2 py-0.5" :class="statusClass(autoStatus[health.auto])">
                  {{ t(`admin.zovocard.bindings.autoStates.${health.auto}`) }}
                </span>
                <p v-if="health.auto === 'paused' && permitText" class="mt-1 text-amber-700 dark:text-amber-300">
                  {{ t(`admin.zovocard.reconcile.reasons.${permitText.key}`, permitText.params) }}
                </p>
                <p v-if="binding.auto_replenish" class="mt-1 text-muted-foreground">
                  {{ t('admin.zovocard.bindings.autoRuleText', {
                    threshold: binding.low_stock_threshold,
                    target: binding.target_stock,
                    perRun: binding.max_per_run,
                    daily: binding.daily_limit,
                  }) }}
                </p>
              </TableCell>
              <TableCell class="px-4 py-3 text-right">
                <div class="flex flex-wrap items-center justify-end gap-x-4 gap-y-2">
                  <div class="flex gap-2">
                    <Button size="sm" variant="outline" @click="openAction(binding, 'sync')">{{ t('admin.zovocard.action.sync') }}</Button>
                    <Button size="sm" variant="outline" @click="openAction(binding, 'issue')">{{ t('admin.zovocard.action.issue') }}</Button>
                    <Button size="sm" variant="outline" class="text-destructive hover:text-destructive dark:text-red-300 dark:hover:text-red-300" :disabled="binding.available_stock === 0" @click="openAction(binding, 'disable')">
                      {{ t('admin.zovocard.action.disable') }}
                    </Button>
                  </div>
                  <div class="flex gap-2">
                    <Button size="sm" variant="outline" @click="openEditBinding(binding)">{{ t('admin.common.edit') }}</Button>
                    <Button size="sm" variant="destructive" :disabled="deletingId === binding.id" @click="handleDeleteBinding(binding)">{{ t('admin.common.delete') }}</Button>
                  </div>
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
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 class="text-lg font-medium">{{ t('admin.zovocard.reconcile.title') }}</h2>
          <p class="text-xs text-muted-foreground">{{ t('admin.zovocard.reconcile.hint') }}</p>
        </div>
        <div class="flex shrink-0 flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
          <span v-if="config && !config.has_api_key" class="whitespace-nowrap text-xs text-muted-foreground">{{ t('admin.zovocard.config.needKey') }}</span>
          <Button class="w-full sm:w-auto" variant="outline" :disabled="reconcileRunning || !config?.has_api_key" @click="handleRunReconcile">
            {{ reconcileRunning ? t('admin.zovocard.reconcile.running') : t('admin.zovocard.reconcile.run') }}
          </Button>
        </div>
      </div>

      <TableSkeleton v-if="reconcileLoading" :columns="4" :rows="3" />
      <p v-else-if="!reconcileState" class="rounded-md border border-dashed border-border px-4 py-8 text-center text-sm text-muted-foreground">
        {{ t('admin.zovocard.reconcile.empty') }}
      </p>
      <template v-else>
        <div v-if="permitText" class="flex flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm" :class="statusClass(reconcile?.restock_permit.allowed ? 'succeeded' : 'uncertain')">
          <span class="font-medium">{{ t('admin.zovocard.reconcile.permit.title') }}: {{ reconcile?.restock_permit.allowed ? t('admin.zovocard.reconcile.permit.allowed') : t('admin.zovocard.reconcile.permit.paused') }}</span>
          <span>{{ t(`admin.zovocard.reconcile.reasons.${permitText.key}`, permitText.params) }}</span>
        </div>

        <div class="grid grid-cols-1 gap-x-6 gap-y-1 text-sm text-muted-foreground sm:grid-cols-2">
          <div>{{ t('admin.zovocard.reconcile.lastRun') }}: {{ formatTime(reconcileState.last_run_at) }}</div>
          <div>
            {{ t('admin.zovocard.reconcile.lastSuccess') }}: {{ reconcileState.succeeded_at ? formatTime(reconcileState.succeeded_at) : t('admin.zovocard.reconcile.neverRun') }}
            <span v-if="reconcile?.stale" class="ml-1 inline-flex rounded-full border px-2 py-0.5 text-xs" :class="statusClass('uncertain')">{{ t('admin.zovocard.reconcile.stale') }}</span>
          </div>
        </div>
        <div v-if="reconcileState.last_error || reconcileState.fail_streak > 0" class="rounded-md border px-3 py-2 text-sm" :class="statusClass('failed')">
          <span v-if="reconcileState.fail_streak > 0" class="font-medium">{{ t('admin.zovocard.reconcile.failStreak', { count: reconcileState.fail_streak }) }}</span>
          <span v-if="reconcileState.last_error" class="ml-2 break-words">{{ t('admin.zovocard.reconcile.lastError') }}: {{ reconcileState.last_error }}</span>
        </div>

        <div class="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
          <div v-for="item in reconcileCounts" :key="item.key" class="rounded-md border px-3 py-2" :class="item.warn ? statusClass('failed') : 'border-border'">
            <div class="text-xs text-muted-foreground">{{ t(`admin.zovocard.reconcile.counts.${item.key}`) }}</div>
            <div class="text-lg font-semibold">{{ item.value }}</div>
          </div>
        </div>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div class="rounded-md border border-border px-3 py-2">
            <div class="text-xs text-muted-foreground">{{ t('admin.zovocard.reconcile.spendable') }}</div>
            <div class="text-lg font-semibold">{{ formatU(reconcileState.spendable_minor) }}</div>
          </div>
          <div class="rounded-md border px-3 py-2" :class="isShort ? statusClass('failed') : 'border-border'">
            <div class="text-xs text-muted-foreground">{{ t('admin.zovocard.reconcile.liability') }}</div>
            <div class="text-lg font-semibold">{{ formatU(reconcileState.liability_minor) }}</div>
            <div v-if="isShort" class="text-xs">{{ t('admin.zovocard.reconcile.short') }}</div>
          </div>
        </div>

        <div>
          <h3 class="mb-2 text-sm font-medium">{{ t('admin.zovocard.reconcile.plans.title') }}</h3>
          <div class="overflow-x-auto">
            <Table class="min-w-[720px]">
              <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
                <TableRow>
                  <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.plans.plan') }}</TableHead>
                  <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.plans.unused') }}</TableHead>
                  <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.plans.importedUnused') }}</TableHead>
                  <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.plans.price') }}</TableHead>
                  <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.plans.cost') }}</TableHead>
                  <TableHead class="px-4 py-3 text-right">{{ t('admin.zovocard.reconcile.plans.liability') }}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-if="planRows.length === 0">
                  <TableCell :colspan="6" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.zovocard.reconcile.plans.empty') }}</TableCell>
                </TableRow>
                <TableRow v-for="{ plan, costReason } in planRows" :key="plan.plan">
                  <TableCell class="px-4 py-3 text-sm">{{ planLabel(plan.plan) }}</TableCell>
                  <TableCell class="px-4 py-3 text-sm">{{ plan.unused }}</TableCell>
                  <TableCell class="px-4 py-3 text-sm">{{ plan.imported_unused }}</TableCell>
                  <TableCell class="px-4 py-3 text-sm">{{ formatPrice(plan.price) }}</TableCell>
                  <TableCell class="px-4 py-3 text-sm">
                    <span v-if="!costReason">{{ formatU(plan.cost_minor) }}</span>
                    <template v-else>
                      <span class="text-amber-700">{{ t('admin.zovocard.reconcile.plans.costUnknown') }}</span>
                      <p class="mt-1 text-xs text-amber-700 dark:text-amber-300">
                        {{ t(`admin.zovocard.reconcile.reasons.${costReason.key}`, costReason.params) }}
                      </p>
                    </template>
                  </TableCell>
                  <TableCell class="px-4 py-3 text-right text-sm font-medium">{{ formatU(plan.liability_minor) }}</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </div>
      </template>

      <div v-if="!reconcileLoading">
        <h3 class="text-sm font-medium">{{ t('admin.zovocard.reconcile.dead.title') }}</h3>
        <p class="mb-2 text-xs text-muted-foreground">{{ t('admin.zovocard.reconcile.dead.hint') }}</p>
        <div class="overflow-x-auto">
          <Table class="min-w-[960px]">
            <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
              <TableRow>
                <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.dead.cdkId') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.dead.plan') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.dead.target') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.dead.status') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.dead.time') }}</TableHead>
                <TableHead class="px-4 py-3">{{ t('admin.zovocard.reconcile.dead.withdrawn') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-if="!reconcile?.dead_codes?.length">
                <TableCell :colspan="6" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.zovocard.reconcile.dead.empty') }}</TableCell>
              </TableRow>
              <TableRow v-for="code in reconcile?.dead_codes ?? []" :key="code.provider_cdk_id">
                <TableCell class="px-4 py-3 text-xs">#{{ code.provider_cdk_id }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">{{ planLabel(code.plan) }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">{{ code.product_id ? targetLabel(code.product_id, code.sku_id) : '-' }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">{{ deadStatusLabel(code.dead_status) }}</TableCell>
                <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatTime(code.dead_at) }}</TableCell>
                <TableCell class="px-4 py-3 text-xs">
                  <span v-if="code.withdrawn">{{ t('admin.zovocard.reconcile.dead.yes') }}</span>
                  <span v-else class="inline-flex rounded-full border px-2 py-0.5 font-medium" :class="statusClass('failed')">
                    {{ t('admin.zovocard.reconcile.dead.no') }} · {{ t('admin.zovocard.reconcile.dead.manual') }}
                  </span>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </div>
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
                  {{ retryingId === job.id ? t('admin.zovocard.jobs.retrying') : t('admin.zovocard.jobs.retry') }}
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
            <Button type="submit" :disabled="savingBinding || !bindingForm.plan || !bindingForm.sku_id">
              {{ savingBinding ? t('admin.zovocard.saving') : t('admin.common.save') }}
            </Button>
          </div>
        </form>
      </DialogScrollContent>
    </Dialog>

    <Dialog v-model:open="actionDialogOpen">
      <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
        <DialogHeader>
          <DialogTitle>{{ t(actionSpec.title) }}</DialogTitle>
        </DialogHeader>
        <form v-if="actionBinding" class="space-y-4" @submit.prevent="handleRunAction">
          <div class="space-y-1 text-sm">
            <p class="font-medium">{{ targetLabel(actionBinding.product_id, actionBinding.sku_id) }} · {{ planLabel(actionBinding.plan) }}</p>
            <p class="text-muted-foreground">
              {{ t('admin.zovocard.action.available', { count: actionBinding.available_stock }) }}
              · {{ t('admin.zovocard.action.autoState', { state: t(`admin.zovocard.bindings.autoStates.${healthOf(actionBinding).auto}`) }) }}
            </p>
          </div>
          <div>
            <label for="zovocard-action-amount" class="mb-1.5 block text-xs font-medium text-muted-foreground">
              {{ t(actionSpec.amountLabel, { max: actionSpec.max(actionBinding) }) }}
            </label>
            <Input
              id="zovocard-action-amount"
              v-model.number="actionAmount"
              type="number"
              min="1"
              :max="actionSpec.max(actionBinding)"
              :aria-invalid="amountCheck?.ok === false"
              aria-describedby="zovocard-action-amount-error"
            />
            <p v-if="amountCheck && !amountCheck.ok" id="zovocard-action-amount-error" class="mt-1.5 text-xs text-destructive">
              {{ t(`admin.zovocard.action.amount.${amountCheck.key}`, amountCheck.params) }}
            </p>
          </div>
          <div v-if="actionMode === 'issue'" class="flex items-baseline justify-between rounded-md border border-border px-3 py-2 text-sm">
            <span class="text-muted-foreground">{{ t('admin.zovocard.action.feeEstimate') }}</span>
            <span class="font-semibold tabular-nums">{{ estimatedFee }}</span>
          </div>
          <p class="text-xs text-muted-foreground">{{ t(actionSpec.hint) }}</p>
          <p v-if="actionMode === 'disable' && actionBinding.auto_replenish" class="rounded-md border px-3 py-2 text-xs" :class="statusClass('uncertain')">
            {{ t('admin.zovocard.action.disableAutoWarning') }}
          </p>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" @click="actionDialogOpen = false">{{ t('admin.common.cancel') }}</Button>
            <Button type="submit" :variant="actionSpec.submitVariant" :disabled="runningAction || !amountCheck?.ok">
              {{ runningAction ? t('admin.zovocard.action.running') : t(actionSpec.title) }}
            </Button>
          </div>
        </form>
      </DialogScrollContent>
    </Dialog>
  </div>
</template>
