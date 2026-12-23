<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { SupplyField, SupplyRowError } from '@/api/supply'
import { Input } from '@/components/ui/input'
import { getLocalizedText } from '@/utils/format'
import { supplyInputType } from '@/utils/supply'

const props = defineProps<{
  fields: SupplyField[]
  errors: SupplyRowError[]
  /** 编辑时传入打码值：留空表示不改，选填字段可以清空。 */
  masked?: Record<string, string>
}>()
const values = defineModel<Record<string, string>>({ required: true })
const cleared = defineModel<string[]>('cleared', { default: () => [] })

const { t } = useI18n()

const errorOf = (key: string) => props.errors.find((item) => item.field === key)?.message
const setValue = (key: string, value: string | number) => {
  values.value = { ...values.value, [key]: String(value) }
}
const toggleCleared = (key: string) => {
  cleared.value = cleared.value.includes(key) ? cleared.value.filter((item) => item !== key) : [...cleared.value, key]
}
</script>

<template>
  <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
    <div v-for="field in fields" :key="field.key">
      <div class="mb-1.5 flex items-center justify-between gap-2">
        <label :for="`supply-${field.key}`" class="text-xs font-medium text-muted-foreground">
          {{ getLocalizedText(field.labels) }}<span v-if="field.required" class="text-destructive"> *</span>
        </label>
        <button
          v-if="masked?.[field.key] && !field.required"
          type="button"
          class="text-xs text-muted-foreground underline underline-offset-2"
          @click="toggleCleared(field.key)"
        >
          {{ cleared.includes(field.key) ? t('admin.supply.entry.undoClear') : t('admin.supply.entry.clear') }}
        </button>
      </div>
      <Input
        :id="`supply-${field.key}`"
        :model-value="values[field.key] ?? ''"
        :type="supplyInputType(field)"
        :maxlength="field.max_length"
        :disabled="cleared.includes(field.key)"
        :placeholder="masked?.[field.key] && !cleared.includes(field.key) ? t('admin.supply.entry.keep', { value: masked[field.key] }) : ''"
        :aria-invalid="Boolean(errorOf(field.key))"
        autocomplete="off"
        spellcheck="false"
        @update:model-value="(value) => setValue(field.key, value)"
      />
      <p v-if="masked?.[field.key] && field.type === 'date'" class="mt-1 text-xs text-muted-foreground">
        {{ t('admin.supply.entry.keep', { value: masked[field.key] }) }}
      </p>
      <p v-if="errorOf(field.key)" class="mt-1 text-xs text-destructive">{{ errorOf(field.key) }}</p>
    </div>
  </div>
</template>
