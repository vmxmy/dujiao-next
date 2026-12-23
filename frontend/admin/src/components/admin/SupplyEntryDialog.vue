<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { supplyAPI, type SupplyRowError, type SupplySpec, type SupplySubmitResult } from '@/api/supply'
import FileInput from '@/components/FileInput.vue'
import SupplyFieldInputs from '@/components/admin/SupplyFieldInputs.vue'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getLocalizedText } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'
import { formatCurrentLocaleSkuSpec } from '@/utils/sku'
import { createProofUploads, PROOF_ACCEPT } from '@/utils/supply'

const props = defineProps<{ specs: SupplySpec[] }>()
const emit = defineEmits<{ submitted: [] }>()
const open = defineModel<boolean>('open', { required: true })

const { t, locale } = useI18n()
const mode = ref<'manual' | 'csv'>('manual')
const specId = ref(0)
const values = ref<Record<string, string>>({})
const supplyPrice = ref('')
const proofFile = ref<File | null>(null)
const csvFile = ref<File | null>(null)
const csvProofs = ref<File[]>([])
const declared = ref(false)
const submitting = ref(false)
const uploadProgress = ref(0)
const errors = ref<SupplyRowError[]>([])

const uploadProofs = createProofUploads(async (file) => (await supplyAPI.uploadSelfProof(file)).data.data.id as number)

const openSpecs = computed(() => props.specs.filter((spec) => spec.enabled && spec.available && spec.account_type))
const fields = computed(() => openSpecs.value.find((spec) => spec.id === specId.value)?.account_type?.fields ?? [])
const ready = computed(() => {
  if (!specId.value || !declared.value) return false
  return mode.value === 'manual' ? Boolean(proofFile.value) : Boolean(csvFile.value) && csvProofs.value.length > 0
})

const specLabel = (spec: SupplySpec) =>
  [getLocalizedText(spec.product_title), formatCurrentLocaleSkuSpec(spec.sku_spec_values ?? undefined, locale.value)].filter(Boolean).join(' / ')

const fieldLabel = (key: string) => {
  const field = fields.value.find((item) => item.key === key)
  if (field) return getLocalizedText(field.labels)
  return key ? t(`admin.supply.fields.${key}`) : '-'
}

watch(open, (value) => {
  if (!value) return
  specId.value = openSpecs.value.length === 1 ? openSpecs.value[0]!.id : 0
  values.value = {}
  supplyPrice.value = ''
  proofFile.value = null
  csvFile.value = null
  csvProofs.value = []
  declared.value = false
  errors.value = []
})
watch([mode, specId], () => {
  errors.value = []
})

const submitManual = async () => {
  const ids = await uploadProofs([proofFile.value!])
  const response = await supplyAPI.submitSelfBatch({
    spec_id: specId.value,
    source_declared: declared.value,
    items: [{ values: values.value, supply_price: supplyPrice.value, payment_proof_id: ids[proofFile.value!.name]! }],
  })
  return response.data.data as SupplySubmitResult
}

const submitCSV = async () => {
  const proofs = await uploadProofs(csvProofs.value, (done) => (uploadProgress.value = done))
  const response = await supplyAPI.importSelfBatch({ specId: specId.value, sourceDeclared: declared.value, file: csvFile.value!, proofs })
  return response.data.data as SupplySubmitResult
}

const submit = async () => {
  submitting.value = true
  uploadProgress.value = 0
  errors.value = []
  try {
    const result = await (mode.value === 'manual' ? submitManual() : submitCSV())
    errors.value = result.errors
    if (result.errors.length === 0) {
      notifySuccess(t('admin.supply.entry.submitted'))
      open.value = false
      emit('submitted')
    }
  } catch {
    // 请求层已提示错误，保留已填内容
  } finally {
    submitting.value = false
  }
}

const downloadTemplate = async () => {
  const response = await supplyAPI.importTemplate(specId.value)
  const url = URL.createObjectURL(response.data as Blob)
  const link = document.createElement('a')
  link.href = url
  link.download = 'supply-import-template.csv'
  link.click()
  URL.revokeObjectURL(url)
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-3xl p-4 sm:p-6" @interact-outside="(e: Event) => e.preventDefault()">
      <DialogHeader>
        <DialogTitle>{{ t('admin.supply.entry.title') }}</DialogTitle>
        <DialogDescription>{{ t('admin.supply.entry.hint') }}</DialogDescription>
      </DialogHeader>
      <form class="space-y-5" @submit.prevent="submit">
        <div>
          <label class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.spec') }}</label>
          <Select :model-value="specId ? String(specId) : ''" @update:model-value="(value) => (specId = Number(value))">
            <SelectTrigger class="h-9 w-full"><SelectValue :placeholder="t('admin.supply.entry.specPlaceholder')" /></SelectTrigger>
            <SelectContent>
              <SelectItem v-for="spec in openSpecs" :key="spec.id" :value="String(spec.id)">{{ specLabel(spec) }}</SelectItem>
            </SelectContent>
          </Select>
          <p v-if="openSpecs.length === 0" class="mt-1 text-xs text-muted-foreground">{{ t('admin.supply.entry.noSpecs') }}</p>
        </div>

        <template v-if="specId">
          <Tabs v-model="mode">
            <TabsList>
              <TabsTrigger value="manual">{{ t('admin.supply.sources.manual') }}</TabsTrigger>
              <TabsTrigger value="csv">{{ t('admin.supply.sources.csv') }}</TabsTrigger>
            </TabsList>
          </Tabs>

          <template v-if="mode === 'manual'">
            <SupplyFieldInputs v-model="values" :fields="fields" :errors="errors" />
            <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div>
                <label for="supply-price" class="mb-1.5 block text-xs font-medium text-muted-foreground">
                  {{ t('admin.supply.fields.supply_price') }}<span class="text-destructive"> *</span>
                </label>
                <Input id="supply-price" v-model="supplyPrice" inputmode="decimal" autocomplete="off" />
                <p class="mt-1 text-xs" :class="errors.some((item) => item.field === 'supply_price') ? 'text-destructive' : 'text-muted-foreground'">
                  {{ t('admin.supply.entry.selfPriceHint') }}
                </p>
              </div>
              <div>
                <span class="mb-1.5 block text-xs font-medium text-muted-foreground">
                  {{ t('admin.supply.fields.payment_proof') }}<span class="text-destructive"> *</span>
                </span>
                <FileInput :accept="PROOF_ACCEPT" :button-text="t('admin.supply.entry.chooseProof')" @change="(files) => (proofFile = files?.[0] ?? null)" />
                <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.supply.entry.proofHint') }}</p>
              </div>
            </div>
          </template>

          <div v-else class="space-y-4">
            <ol class="list-decimal space-y-3 pl-5 text-sm">
              <li>
                {{ t('admin.supply.entry.csvStepTemplate') }}
                <Button type="button" variant="outline" size="sm" class="ml-2" @click="downloadTemplate">{{ t('admin.supply.entry.downloadTemplate') }}</Button>
              </li>
              <li>
                {{ t('admin.supply.entry.csvStepProofs') }}
                <FileInput
                  class="mt-2"
                  multiple
                  :accept="PROOF_ACCEPT"
                  :button-text="t('admin.supply.entry.chooseProofs')"
                  @change="(files) => (csvProofs = Array.from(files ?? []))"
                />
              </li>
              <li>
                {{ t('admin.supply.entry.csvStepFile') }}
                <FileInput class="mt-2" accept=".csv,text/csv" :button-text="t('admin.supply.entry.chooseCsv')" @change="(files) => (csvFile = files?.[0] ?? null)" />
              </li>
            </ol>
          </div>

          <div v-if="errors.length" role="alert" class="rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm">
            <p class="font-medium text-destructive">{{ t('admin.supply.entry.errorTitle', { count: errors.length }) }}</p>
            <ul class="mt-2 max-h-56 space-y-1 overflow-y-auto text-xs">
              <li v-for="(item, index) in errors" :key="index">
                <span v-if="mode === 'csv'" class="font-medium">{{ t('admin.supply.entry.errorRow', { row: item.row }) }}</span>
                {{ fieldLabel(item.field) }}: {{ item.message }}
              </li>
            </ul>
          </div>

          <label class="flex items-start gap-2 text-sm">
            <Checkbox v-model="declared" class="mt-0.5" />
            <span>{{ t('admin.supply.entry.declaration') }}</span>
          </label>
        </template>

        <div class="flex items-center justify-end gap-2">
          <span v-if="submitting && mode === 'csv'" class="text-xs text-muted-foreground">
            {{ t('admin.supply.entry.uploading', { done: uploadProgress, total: csvProofs.length }) }}
          </span>
          <Button type="button" variant="outline" :disabled="submitting" @click="open = false">{{ t('admin.common.cancel') }}</Button>
          <Button type="submit" :disabled="!ready || submitting">{{ t('admin.supply.entry.submit') }}</Button>
        </div>
      </form>
    </DialogScrollContent>
  </Dialog>
</template>
