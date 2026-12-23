<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'

const props = defineProps<{
  title: string
  description?: string
  destructive?: boolean
  /** 非空时多一个必填输入框，内容作为 run 的第二个参数。 */
  extraLabel?: string
  run: (reason: string, extra: string) => Promise<unknown>
}>()
const open = defineModel<boolean>('open', { required: true })

const { t } = useI18n()
const reason = ref('')
const extra = ref('')
const running = ref(false)

watch(open, (value) => {
  if (!value) return
  reason.value = ''
  extra.value = ''
})

const submit = async () => {
  running.value = true
  try {
    await props.run(reason.value.trim(), props.extraLabel ? extra.value.trim() : '')
    open.value = false
  } catch {
    // 请求层已提示错误，保留弹窗与已填的原因
  } finally {
    running.value = false
  }
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
      <DialogHeader>
        <DialogTitle>{{ title }}</DialogTitle>
        <DialogDescription v-if="description">{{ description }}</DialogDescription>
      </DialogHeader>
      <form class="space-y-4" @submit.prevent="submit">
        <div>
          <label for="supply-reason" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.reason') }}</label>
          <Textarea id="supply-reason" v-model="reason" rows="3" maxlength="500" />
        </div>
        <div v-if="extraLabel">
          <label for="supply-reason-extra" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ extraLabel }}</label>
          <Textarea id="supply-reason-extra" v-model="extra" rows="2" maxlength="500" />
        </div>
        <div class="flex justify-end gap-2">
          <Button type="button" variant="outline" :disabled="running" @click="open = false">{{ t('admin.common.cancel') }}</Button>
          <Button type="submit" :variant="destructive ? 'destructive' : 'default'" :disabled="running || !reason.trim() || (Boolean(extraLabel) && !extra.trim())">
            {{ t('admin.common.confirm') }}
          </Button>
        </div>
      </form>
    </DialogScrollContent>
  </Dialog>
</template>
