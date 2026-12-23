<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { supplyAPI, VIOLATION_KINDS, type SupplyViolationResult, type ViolationKind } from '@/api/supply'
import { Button } from '@/components/ui/button'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { notifySuccess } from '@/utils/notify'

/** target 指明标记单个号还是整批。 */
const props = defineProps<{ target: { scope: 'item' | 'batch'; id: number } | null }>()
const emit = defineEmits<{ close: []; marked: [] }>()

const { t } = useI18n()
const kind = ref<ViolationKind | ''>('')
const reason = ref('')
const basis = ref('')
const submitting = ref(false)

watch(
  () => props.target,
  () => {
    kind.value = ''
    reason.value = ''
    basis.value = ''
  },
)

const submit = async () => {
  const target = props.target!
  submitting.value = true
  try {
    const data = { kind: kind.value as ViolationKind, reason: reason.value.trim(), basis: basis.value.trim() }
    const response = target.scope === 'item' ? await supplyAPI.markItemViolation(target.id, data) : await supplyAPI.markBatchViolation(target.id, data)
    notifySuccess(t('admin.supply.violation.result', { ...(response.data.data as SupplyViolationResult) }))
    emit('marked')
    emit('close')
  } catch {
    // 请求层已提示错误，保留已填内容
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <Dialog :open="target !== null" @update:open="(value) => { if (!value) emit('close') }">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
      <DialogHeader>
        <DialogTitle>{{ t(target?.scope === 'batch' ? 'admin.supply.violation.batchTitle' : 'admin.supply.violation.itemTitle', { id: target?.id ?? '' }) }}</DialogTitle>
        <DialogDescription>{{ t('admin.supply.violation.hint') }}</DialogDescription>
      </DialogHeader>
      <form class="space-y-4" @submit.prevent="submit">
        <div>
          <span class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.violation.kind') }}</span>
          <Select v-model="kind">
            <SelectTrigger class="w-full" :aria-label="t('admin.supply.violation.kind')"><SelectValue :placeholder="t('admin.supply.violation.kindPlaceholder')" /></SelectTrigger>
            <SelectContent>
              <SelectItem v-for="value in VIOLATION_KINDS" :key="value" :value="value">{{ t(`admin.supply.violation.kinds.${value}`) }}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div>
          <label for="violation-reason" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.violation.reason') }}</label>
          <Textarea id="violation-reason" v-model="reason" rows="2" maxlength="500" />
        </div>
        <div>
          <label for="violation-basis" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.violation.basis') }}</label>
          <Textarea id="violation-basis" v-model="basis" rows="3" maxlength="500" />
        </div>
        <div class="flex justify-end gap-2">
          <Button type="button" variant="outline" :disabled="submitting" @click="emit('close')">{{ t('admin.common.cancel') }}</Button>
          <Button type="submit" variant="destructive" :disabled="submitting || !kind || !reason.trim() || !basis.trim()">{{ t('admin.supply.violation.mark') }}</Button>
        </div>
      </form>
    </DialogScrollContent>
  </Dialog>
</template>
