<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { supplyAPI, type SupplyAccountType, type SupplyDelistResult, type SupplySpec, type SupplySupplier } from '@/api/supply'
import type { AdminProduct, AdminProductSKU } from '@/api/types'
import ListPagination from '@/components/ListPagination.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import SupplyReasonDialog from '@/components/admin/SupplyReasonDialog.vue'
import { Button } from '@/components/ui/button'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { useListPage } from '@/composables/useListPage'
import { formatDate, getLocalizedText } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'
import { formatCurrentLocaleSkuSpec } from '@/utils/sku'
import { supplyStatusClass } from '@/utils/supply'

const { t, locale } = useI18n()

const { loading, items: suppliers, pagination, fetchData, changePage, refresh } = useListPage<SupplySupplier>({
  fetchFn: async (page) => {
    const response = await supplyAPI.suppliers({ page, page_size: 20 })
    return { items: (response.data.data as SupplySupplier[]) ?? [], pagination: response.data.pagination }
  },
})

const supplierDialogOpen = ref(false)
const editingSupplier = ref<SupplySupplier | null>(null)
const supplierForm = reactive({ user_email: '', name: '', note: '' })
const saving = ref(false)

const openSupplier = (supplier: SupplySupplier | null) => {
  editingSupplier.value = supplier
  Object.assign(supplierForm, { user_email: '', name: supplier?.name ?? '', note: supplier?.note ?? '' })
  supplierDialogOpen.value = true
}

const saveSupplier = async () => {
  saving.value = true
  try {
    if (editingSupplier.value) {
      await supplyAPI.updateSupplier(editingSupplier.value.id, { name: supplierForm.name, note: supplierForm.note })
    } else {
      await supplyAPI.createSupplier({ ...supplierForm })
    }
    supplierDialogOpen.value = false
    notifySuccess()
    refresh()
  } catch {
    // 请求层已提示错误，保留已填内容
  } finally {
    saving.value = false
  }
}

const disableOpen = ref(false)
const disabling = ref<SupplySupplier | null>(null)
const askDisable = (supplier: SupplySupplier) => {
  disabling.value = supplier
  disableOpen.value = true
}
const disableSupplier = async (reason: string) => {
  const response = await supplyAPI.disableSupplier(disabling.value!.id, reason)
  notifySuccess(t('admin.supply.delistResult', { ...(response.data.data as SupplyDelistResult) }))
  refresh()
}
const enableSupplier = async (supplier: SupplySupplier) => {
  await supplyAPI.enableSupplier(supplier.id)
  notifySuccess()
  refresh()
}

const specs = ref<SupplySpec[]>([])
const specsLoading = ref(true)
const accountTypes = ref<SupplyAccountType[]>([])
const specDialogOpen = ref(false)
const specForm = reactive({ product_id: 0, sku_id: 0, account_type_code: '', delist_days: 7 })
const products = ref<AdminProduct[]>([])
const productKeyword = ref('')
const skus = ref<AdminProductSKU[]>([])

const accountTypeCodes = computed(() => [...new Map(accountTypes.value.map((item) => [item.code, item])).values()])

const loadSpecs = async () => {
  specsLoading.value = true
  try {
    specs.value = ((await supplyAPI.specs()).data.data as SupplySpec[]) ?? []
  } finally {
    specsLoading.value = false
  }
}

const searchProducts = async () => {
  const response = await adminAPI.getProducts({ page: 1, page_size: 50, fulfillment_type: 'auto', search: productKeyword.value.trim() || undefined })
  products.value = ((response.data.data as AdminProduct[]) ?? []).filter((item) => item.fulfillment_type === 'auto')
}

const openSpec = async () => {
  Object.assign(specForm, { product_id: 0, sku_id: 0, account_type_code: accountTypeCodes.value[0]?.code ?? '', delist_days: 7 })
  skus.value = []
  productKeyword.value = ''
  specDialogOpen.value = true
  await searchProducts()
}

const selectProduct = async (value: unknown) => {
  specForm.product_id = Number(value)
  specForm.sku_id = 0
  const product = (await adminAPI.getProduct(specForm.product_id)).data.data as AdminProduct
  skus.value = (product.skus ?? []).filter((sku) => sku.is_active)
  if (skus.value.length === 1) specForm.sku_id = Number(skus.value[0]!.id)
}

const saveSpec = async () => {
  saving.value = true
  try {
    await supplyAPI.createSpec({ ...specForm, delist_days: Number(specForm.delist_days), enabled: true })
    specDialogOpen.value = false
    notifySuccess()
    await loadSpecs()
  } catch {
    // 请求层已提示错误，保留已选内容
  } finally {
    saving.value = false
  }
}

const updateSpec = async (spec: SupplySpec, change: { enabled?: boolean; delist_days?: number }) => {
  try {
    await supplyAPI.updateSpec(spec.id, { account_type_code: spec.account_type_code, enabled: spec.enabled, ...change })
    notifySuccess()
  } finally {
    await loadSpecs()
  }
}

const skuLabel = (sku: AdminProductSKU) =>
  [sku.sku_code, formatCurrentLocaleSkuSpec(sku.spec_values, locale.value)].filter(Boolean).join(' · ') || `#${sku.id}`
const specLabel = (spec: SupplySpec) =>
  [getLocalizedText(spec.product_title) || `#${spec.product_id}`, formatCurrentLocaleSkuSpec(spec.sku_spec_values ?? undefined, locale.value)].filter(Boolean).join(' / ')

onMounted(async () => {
  await Promise.all([fetchData(), loadSpecs()])
  accountTypes.value = ((await supplyAPI.accountTypes()).data.data as SupplyAccountType[]) ?? []
})
</script>

<template>
  <div class="space-y-6">
    <div>
      <h1 class="text-2xl font-semibold">{{ t('admin.supply.suppliers.title') }}</h1>
      <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.supply.suppliers.subtitle') }}</p>
    </div>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <h2 class="text-lg font-medium">{{ t('admin.supply.supplier') }}</h2>
        <Button @click="openSupplier(null)">{{ t('admin.supply.suppliers.create') }}</Button>
      </div>
      <div class="overflow-x-auto">
        <Table class="min-w-[760px]">
          <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="px-4 py-3">{{ t('admin.supply.suppliers.name') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.suppliers.email') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.status') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.suppliers.openedAt') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.actions') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-if="loading">
              <TableCell :colspan="5" class="p-0"><TableSkeleton :columns="5" :rows="3" /></TableCell>
            </TableRow>
            <TableRow v-for="supplier in suppliers" v-else :key="supplier.id">
              <TableCell class="px-4 py-3 text-sm">
                {{ supplier.name }}
                <span v-if="supplier.is_self" class="ml-1 text-xs text-muted-foreground">{{ t('admin.supply.suppliers.self') }}</span>
                <p v-if="supplier.note" class="mt-1 max-w-xs truncate text-xs text-muted-foreground" :title="supplier.note">{{ supplier.note }}</p>
              </TableCell>
              <TableCell class="px-4 py-3 text-sm">{{ supplier.user_email || '-' }}</TableCell>
              <TableCell class="px-4 py-3">
                <span class="inline-flex rounded-full border px-2 py-0.5 text-xs" :class="supplyStatusClass(supplier.status === 'active' ? 'approved' : 'rejected')">
                  {{ t(`admin.supply.suppliers.statuses.${supplier.status}`) }}
                </span>
              </TableCell>
              <TableCell class="px-4 py-3 text-xs text-muted-foreground">{{ formatDate(supplier.created_at) }}</TableCell>
              <TableCell class="px-4 py-3">
                <div class="flex justify-end gap-2">
                  <Button size="sm" variant="outline" as-child>
                    <RouterLink :to="{ path: '/supply-items', query: { supplier_id: supplier.id } }">{{ t('admin.supply.suppliers.viewItems') }}</RouterLink>
                  </Button>
                  <Button size="sm" variant="outline" @click="openSupplier(supplier)">{{ t('admin.common.edit') }}</Button>
                  <template v-if="!supplier.is_self">
                    <Button v-if="supplier.status === 'active'" size="sm" variant="destructive" @click="askDisable(supplier)">{{ t('admin.supply.suppliers.disable') }}</Button>
                    <Button v-else size="sm" variant="outline" @click="enableSupplier(supplier)">{{ t('admin.supply.suppliers.enable') }}</Button>
                  </template>
                </div>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <ListPagination :page="pagination.page" :total-page="pagination.total_page" :total="pagination.total" @change-page="changePage" />
    </section>

    <section class="space-y-4 rounded-lg border border-border bg-card p-4 sm:p-6">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 class="text-lg font-medium">{{ t('admin.supply.specs.title') }}</h2>
          <p class="text-xs text-muted-foreground">{{ t('admin.supply.specs.hint') }}</p>
        </div>
        <Button class="shrink-0" @click="openSpec">{{ t('admin.supply.specs.create') }}</Button>
      </div>
      <div class="overflow-x-auto">
        <Table class="min-w-[640px]">
          <TableHeader class="bg-muted/40 text-xs uppercase text-muted-foreground">
            <TableRow>
              <TableHead class="px-4 py-3">{{ t('admin.supply.spec') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.specs.accountType') }}</TableHead>
              <TableHead class="px-4 py-3">{{ t('admin.supply.specs.delistDays') }}</TableHead>
              <TableHead class="px-4 py-3 text-right">{{ t('admin.supply.specs.enabled') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-if="specsLoading">
              <TableCell :colspan="4" class="p-0"><TableSkeleton :columns="4" :rows="2" /></TableCell>
            </TableRow>
            <TableRow v-else-if="specs.length === 0">
              <TableCell :colspan="4" class="px-4 py-8 text-center text-muted-foreground">{{ t('admin.supply.specs.empty') }}</TableCell>
            </TableRow>
            <TableRow v-for="spec in specs" v-else :key="spec.id">
              <TableCell class="px-4 py-3 text-sm">
                {{ specLabel(spec) }}
                <p v-if="!spec.available" class="mt-1 text-xs text-destructive">{{ t('admin.supply.specs.unavailable') }}</p>
              </TableCell>
              <TableCell class="px-4 py-3 text-sm">
                {{ spec.account_type ? `${getLocalizedText(spec.account_type.name)} v${spec.account_type.version}` : spec.account_type_code }}
              </TableCell>
              <TableCell class="px-4 py-3">
                <Input
                  type="number"
                  min="0"
                  max="365"
                  class="w-24"
                  :aria-label="t('admin.supply.specs.delistDays')"
                  :model-value="spec.delist_days"
                  @change="(event: Event) => updateSpec(spec, { delist_days: Number((event.target as HTMLInputElement).value) })"
                />
              </TableCell>
              <TableCell class="px-4 py-3 text-right">
                <Switch :model-value="spec.enabled" :aria-label="t('admin.supply.specs.enabled')" @update:model-value="(value: boolean) => updateSpec(spec, { enabled: value })" />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
    </section>

    <Dialog v-model:open="supplierDialogOpen">
      <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
        <DialogHeader>
          <DialogTitle>{{ editingSupplier ? t('admin.supply.suppliers.edit') : t('admin.supply.suppliers.create') }}</DialogTitle>
          <DialogDescription v-if="!editingSupplier">{{ t('admin.supply.suppliers.createHint') }}</DialogDescription>
        </DialogHeader>
        <form class="space-y-4" @submit.prevent="saveSupplier">
          <div v-if="!editingSupplier">
            <label for="supplier-email" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.suppliers.email') }}</label>
            <Input id="supplier-email" v-model="supplierForm.user_email" type="email" autocomplete="off" required />
          </div>
          <div>
            <label for="supplier-name" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.suppliers.name') }}</label>
            <Input id="supplier-name" v-model="supplierForm.name" maxlength="100" required />
          </div>
          <div>
            <label for="supplier-note" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.suppliers.note') }}</label>
            <Textarea id="supplier-note" v-model="supplierForm.note" rows="3" />
          </div>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" @click="supplierDialogOpen = false">{{ t('admin.common.cancel') }}</Button>
            <Button type="submit" :disabled="saving">{{ t('admin.common.save') }}</Button>
          </div>
        </form>
      </DialogScrollContent>
    </Dialog>

    <Dialog v-model:open="specDialogOpen">
      <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
        <DialogHeader>
          <DialogTitle>{{ t('admin.supply.specs.create') }}</DialogTitle>
          <DialogDescription>{{ t('admin.supply.specs.createHint') }}</DialogDescription>
        </DialogHeader>
        <form class="space-y-4" @submit.prevent="saveSpec">
          <div class="flex gap-2">
            <Input v-model="productKeyword" :placeholder="t('admin.supply.specs.searchProduct')" @keydown.enter.prevent="searchProducts" />
            <Button type="button" variant="outline" @click="searchProducts">{{ t('admin.common.search') }}</Button>
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.specs.product') }}</label>
            <Select :model-value="specForm.product_id ? String(specForm.product_id) : ''" @update:model-value="selectProduct">
              <SelectTrigger class="h-9 w-full"><SelectValue :placeholder="t('admin.supply.specs.productPlaceholder')" /></SelectTrigger>
              <SelectContent>
                <SelectItem v-for="product in products" :key="product.id" :value="String(product.id)">#{{ product.id }} {{ getLocalizedText(product.title || {}) }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">SKU</label>
            <Select :model-value="specForm.sku_id ? String(specForm.sku_id) : ''" :disabled="skus.length === 0" @update:model-value="(value: unknown) => (specForm.sku_id = Number(value))">
              <SelectTrigger class="h-9 w-full"><SelectValue :placeholder="t('admin.supply.specs.skuPlaceholder')" /></SelectTrigger>
              <SelectContent>
                <SelectItem v-for="sku in skus" :key="sku.id" :value="String(sku.id)">{{ skuLabel(sku) }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.specs.accountType') }}</label>
            <Select v-model="specForm.account_type_code">
              <SelectTrigger class="h-9 w-full"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem v-for="accountType in accountTypeCodes" :key="accountType.code" :value="accountType.code">{{ getLocalizedText(accountType.name) }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div>
            <label for="spec-delist-days" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.specs.delistDays') }}</label>
            <Input id="spec-delist-days" v-model="specForm.delist_days" type="number" min="0" max="365" required />
            <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.supply.specs.delistDaysHint') }}</p>
          </div>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" @click="specDialogOpen = false">{{ t('admin.common.cancel') }}</Button>
            <Button type="submit" :disabled="saving || !specForm.sku_id">{{ t('admin.common.save') }}</Button>
          </div>
        </form>
      </DialogScrollContent>
    </Dialog>

    <SupplyReasonDialog
      v-model:open="disableOpen"
      destructive
      :title="t('admin.supply.suppliers.disableTitle', { name: disabling?.name ?? '' })"
      :description="t('admin.supply.suppliers.disableHint')"
      :run="disableSupplier"
    />
  </div>
</template>
