<template>
  <div>
    <input ref="input" type="file" class="hidden" :accept="accept" :multiple="multiple" @change="onChange" />
    <div class="flex min-w-0 items-center gap-3">
      <Button type="button" variant="outline" size="sm" class="shrink-0" @click="input?.click()">
        <Upload class="h-3.5 w-3.5" />{{ label }}
      </Button>
      <span class="min-w-0 truncate text-xs text-muted-foreground">{{ summary }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Upload } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'

const props = defineProps<{ modelValue: File[]; accept: string; label: string; multiple?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [files: File[]] }>()

const { t } = useI18n()
const input = ref<HTMLInputElement | null>(null)
const summary = computed(() => {
  if (props.modelValue.length === 0) return t('supplierConsole.submit.noFile')
  return props.modelValue.length === 1 ? props.modelValue[0]!.name : t('supplierConsole.submit.fileCount', { count: props.modelValue.length })
})

const onChange = (event: Event) => {
  const target = event.target as HTMLInputElement
  emit('update:modelValue', Array.from(target.files ?? []))
  // 清空后再次选择同名文件（例如改好的表格）也会触发 change
  target.value = ''
}
</script>
