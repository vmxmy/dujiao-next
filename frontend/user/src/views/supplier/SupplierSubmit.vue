<template>
  <div class="space-y-5">
    <ResellerSectionHeader :title="t('supplierConsole.nav.submit')" :description="t('supplierConsole.submit.description')" />
    <Alert v-if="error" variant="destructive"><AlertDescription>{{ error }}</AlertDescription></Alert>
    <ResellerPageState v-if="loading" loading :title="t('resellerConsole.common.loading')" />
    <ResellerPageState v-else-if="specs.length === 0" :title="t('supplierConsole.submit.noSpecs')" :description="t('supplierConsole.submit.noSpecsHint')" :icon="FilePlus2" />

    <Card v-else class="p-4 sm:p-6">
      <form class="space-y-6" @submit.prevent="submit">
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <FormField :label="t('supplierConsole.fields.spec')" required>
            <template #default="{ id }">
              <Select :model-value="specId ? String(specId) : ''" @update:model-value="(value) => (specId = Number(value))">
                <SelectTrigger :id="id" class="w-full"><SelectValue :placeholder="t('supplierConsole.submit.specPlaceholder')" /></SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="item in specs" :key="item.id" :value="String(item.id)">{{ productLabel(item) }}</SelectItem>
                </SelectContent>
              </Select>
            </template>
          </FormField>
          <div>
            <p class="mb-2 text-xs font-semibold text-muted-foreground">{{ t('supplierConsole.submit.mode') }}</p>
            <div class="inline-flex rounded-xl bg-muted p-1" role="group">
              <button
                v-for="value in MODES"
                :key="value"
                type="button"
                class="rounded-lg px-4 py-1.5 text-sm font-medium transition-colors focus-visible:outline-2 focus-visible:outline-foreground"
                :class="mode === value ? 'bg-card text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground'"
                :aria-pressed="mode === value"
                @click="mode = value"
              >
                {{ t(`supplierConsole.submit.${value}`) }}
              </button>
            </div>
          </div>
        </div>

        <template v-if="spec">
          <template v-if="mode === 'manual'">
            <SupplierFieldInputs v-model="values" :fields="spec.account_type.fields" :errors="errors" />
            <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
              <FormField :label="t('supplierConsole.fields.supply_price')" required :error="errorOf('supply_price')" :hint="t('supplierConsole.submit.priceHint')">
                <template #default="{ id, hasError, describedBy }">
                  <Input :id="id" v-model="supplyPrice" inputmode="decimal" autocomplete="off" :aria-invalid="hasError" :aria-describedby="describedBy" />
                </template>
              </FormField>
              <FormField :label="t('supplierConsole.fields.payment_proof')" required :error="errorOf('payment_proof')" :hint="t('supplierConsole.submit.proofHint')">
                <SupplierFilePicker v-model="proofFiles" :accept="PROOF_ACCEPT" :label="t('supplierConsole.submit.chooseFile')" />
              </FormField>
            </div>
          </template>

          <ol v-else class="list-decimal space-y-5 pl-5 text-sm">
            <li>
              <p>{{ t('supplierConsole.submit.stepTemplate') }}</p>
              <Button type="button" variant="outline" size="sm" class="mt-2" @click="downloadTemplate"><Download class="h-3.5 w-3.5" />{{ t('supplierConsole.submit.downloadTemplate') }}</Button>
            </li>
            <li>
              <p class="mb-2">{{ t('supplierConsole.submit.stepProofs') }}</p>
              <SupplierFilePicker v-model="csvProofs" multiple :accept="PROOF_ACCEPT" :label="t('supplierConsole.submit.chooseFiles')" />
              <p class="mt-1.5 text-xs text-muted-foreground">{{ t('supplierConsole.submit.proofHint') }}</p>
            </li>
            <li>
              <p class="mb-2">{{ t('supplierConsole.submit.stepFile') }}</p>
              <SupplierFilePicker v-model="csvFiles" accept=".csv,text/csv" :label="t('supplierConsole.submit.chooseFile')" />
            </li>
          </ol>

          <Alert v-if="errors.length" variant="destructive">
            <AlertDescription>
              <p class="font-semibold">{{ t('supplierConsole.submit.errorTitle', { count: errors.length }) }}</p>
              <ul class="mt-2 max-h-64 space-y-1 overflow-y-auto text-xs">
                <li v-for="(item, index) in errors" :key="index">
                  <span v-if="mode === 'csv'" class="font-semibold">{{ t('supplierConsole.submit.errorRow', { row: item.row }) }}</span>
                  {{ fieldLabel(item.field) }}: {{ item.message }}
                </li>
              </ul>
            </AlertDescription>
          </Alert>

          <label class="flex items-start gap-2.5 rounded-xl bg-muted/60 p-4 text-sm">
            <Checkbox v-model="declared" class="mt-0.5" />
            <span>{{ t('supplierConsole.submit.declaration') }}</span>
          </label>

          <div class="flex items-center justify-end gap-3">
            <span v-if="submitting && mode === 'csv'" class="text-xs text-muted-foreground" aria-live="polite">
              {{ t('supplierConsole.submit.uploading', { done: uploaded, total: csvProofs.length }) }}
            </span>
            <Button type="submit" :disabled="!ready || submitting">{{ t('supplierConsole.submit.submit') }}</Button>
          </div>
        </template>
      </form>
    </Card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Download, FilePlus2 } from 'lucide-vue-next'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { supplierAPI, type SupplierRowError, type SupplierSpec } from '../../api/supplier'
import FormField from '../../components/FormField.vue'
import ResellerPageState from '../../components/reseller-console/ResellerPageState.vue'
import ResellerSectionHeader from '../../components/reseller-console/ResellerSectionHeader.vue'
import SupplierFieldInputs from '../../components/supplier/SupplierFieldInputs.vue'
import SupplierFilePicker from '../../components/supplier/SupplierFilePicker.vue'
import { useSupplierText } from '../../composables/supplier/useSupplierText'
import { toast } from '../../composables/useToast'
import { createProofUploads, PROOF_ACCEPT } from '../../utils/supplierConsole'

const MODES = ['manual', 'csv'] as const
const { t } = useI18n()
const router = useRouter()
const { supplierText, productLabel } = useSupplierText()

const specs = ref<SupplierSpec[]>([])
const specId = ref(0)
const loading = ref(true)
const error = ref('')
const mode = ref<(typeof MODES)[number]>('manual')
const values = ref<Record<string, string>>({})
const supplyPrice = ref('')
const proofFiles = ref<File[]>([])
const csvFiles = ref<File[]>([])
const csvProofs = ref<File[]>([])
const declared = ref(false)
const submitting = ref(false)
const uploaded = ref(0)
const errors = ref<SupplierRowError[]>([])

const uploadProofs = createProofUploads(async (file) => (await supplierAPI.uploadProof(file)).data.data.id as number)
const spec = computed(() => specs.value.find((item) => item.id === specId.value))
const ready = computed(() => {
  if (!declared.value) return false
  return mode.value === 'manual' ? proofFiles.value.length === 1 : csvFiles.value.length === 1 && csvProofs.value.length > 0
})

const errorOf = (key: string) => (mode.value === 'manual' ? errors.value.find((item) => item.field === key)?.message : undefined)
const fieldLabel = (key: string) => {
  const field = spec.value?.account_type.fields.find((item) => item.key === key)
  if (field) return supplierText(field.labels)
  return key ? t(`supplierConsole.fields.${key}`) : '-'
}

watch([mode, specId], () => {
  errors.value = []
})

const send = async () => {
  if (mode.value === 'manual') {
    const file = proofFiles.value[0]!
    const ids = await uploadProofs([file])
    return supplierAPI.submit({
      spec_id: specId.value,
      source_declared: declared.value,
      items: [{ values: values.value, supply_price: supplyPrice.value, payment_proof_id: ids[file.name]! }],
    })
  }
  const proofs = await uploadProofs(csvProofs.value, (done) => (uploaded.value = done))
  return supplierAPI.importBatch({ specId: specId.value, sourceDeclared: declared.value, file: csvFiles.value[0]!, proofs })
}

const submit = async () => {
  submitting.value = true
  uploaded.value = 0
  error.value = ''
  errors.value = []
  try {
    const result = (await send()).data.data as { batch_id: number; errors: SupplierRowError[] }
    errors.value = result.errors
    if (result.errors.length === 0) {
      toast.success(t('supplierConsole.submit.submitted'))
      await router.push({ path: '/supplier', query: { batch_id: result.batch_id } })
    }
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t('common.api.requestFailed')
    window.scrollTo({ top: 0, behavior: 'smooth' })
  } finally {
    submitting.value = false
  }
}

const downloadTemplate = async () => {
  const url = URL.createObjectURL((await supplierAPI.importTemplate(specId.value)).data as Blob)
  const link = document.createElement('a')
  link.href = url
  link.download = 'supply-import-template.csv'
  link.click()
  URL.revokeObjectURL(url)
}

onMounted(async () => {
  try {
    specs.value = (await supplierAPI.specs()).data.data ?? []
    if (specs.value.length === 1) specId.value = specs.value[0]!.id
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t('common.api.requestFailed')
  } finally {
    loading.value = false
  }
})
</script>
