<template>
  <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
    <FormField
      v-for="field in fields"
      :key="field.key"
      :label="supplierText(field.labels)"
      :required="field.required && !masked"
      :error="errorOf(field.key)"
      :hint="masked?.[field.key] ? t('supplierConsole.edit.current', { value: masked[field.key] }) : ''"
    >
      <template #default="{ id, hasError, describedBy }">
        <Input
          :id="id"
          :model-value="modelValue[field.key] ?? ''"
          :type="field.type === 'date' ? 'date' : 'text'"
          :maxlength="field.max_length"
          :disabled="cleared.includes(field.key)"
          :aria-invalid="hasError"
          :aria-describedby="describedBy"
          autocomplete="off"
          spellcheck="false"
          @update:model-value="(value: string | number) => emit('update:modelValue', { ...modelValue, [field.key]: String(value) })"
        />
        <label v-if="masked?.[field.key] && !field.required" class="mt-1.5 flex items-center gap-2 text-xs text-muted-foreground">
          <Checkbox :model-value="cleared.includes(field.key)" @update:model-value="(value: boolean | 'indeterminate') => setCleared(field.key, value === true)" />
          {{ t('supplierConsole.edit.clear') }}
        </label>
      </template>
    </FormField>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import FormField from '../FormField.vue'
import type { SupplierField, SupplierRowError } from '../../api/supplier'
import { useSupplierText } from '../../composables/supplier/useSupplierText'

const props = withDefaults(
  defineProps<{
    modelValue: Record<string, string>
    fields: SupplierField[]
    errors: SupplierRowError[]
    /** 编辑时传入打码值：留空表示不改，选填字段可以清空。 */
    masked?: Record<string, string>
    cleared?: string[]
  }>(),
  { cleared: () => [] },
)
const emit = defineEmits<{
  'update:modelValue': [value: Record<string, string>]
  'update:cleared': [value: string[]]
}>()

const { t } = useI18n()
const { supplierText } = useSupplierText()

const errorOf = (key: string) => props.errors.find((item) => item.field === key)?.message
const setCleared = (key: string, value: boolean) =>
  emit('update:cleared', value ? [...props.cleared, key] : props.cleared.filter((item) => item !== key))
</script>
