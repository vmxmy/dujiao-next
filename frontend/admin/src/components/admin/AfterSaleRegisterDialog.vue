<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { accountAfterSaleAPI } from '@/api/accountAfterSale'
import type { AdminOrderAccount } from '@/api/types'
import FileInput from '@/components/FileInput.vue'
import { Button } from '@/components/ui/button'
import { Dialog, DialogDescription, DialogHeader, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { formatDate, toRFC3339 } from '@/utils/format'
import { PROOF_ACCEPT } from '@/utils/supply'

const props = defineProps<{ account: AdminOrderAccount | null }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ registered: [id: number] }>()

const { t } = useI18n()
const contactAt = ref('')
const reason = ref('')
const screenshots = ref<File[]>([])
const submitting = ref(false)

watch(open, (value) => {
  if (!value) return
  contactAt.value = ''
  reason.value = ''
  screenshots.value = []
})

const submit = async () => {
  submitting.value = true
  try {
    const response = await accountAfterSaleAPI.register({
      deliveryId: props.account!.delivery_id,
      firstContactAt: toRFC3339(contactAt.value) ?? '',
      reason: reason.value.trim(),
      screenshots: screenshots.value,
    })
    open.value = false
    emit('registered', response.data.data.id as number)
  } catch {
    // 请求层已提示错误，保留已填内容
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-lg p-4 sm:p-6">
      <DialogHeader>
        <DialogTitle>{{ t('admin.supply.afterSale.register') }}</DialogTitle>
        <DialogDescription v-if="account">
          {{ t('admin.supply.item') }} #{{ account.item_id }} · {{ t('admin.supply.afterSale.deliveredAt') }} {{ formatDate(account.delivered_at) }}
        </DialogDescription>
      </DialogHeader>
      <form class="space-y-4" @submit.prevent="submit">
        <div>
          <label for="after-sale-contact" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.afterSale.firstContactAt') }}</label>
          <Input id="after-sale-contact" v-model="contactAt" type="datetime-local" step="1" />
          <p v-if="account" class="mt-1 text-xs text-muted-foreground">{{ t('admin.supply.afterSale.contactHint', { time: formatDate(account.warranty_ends_at) }) }}</p>
        </div>
        <div>
          <label for="after-sale-reason" class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.reason') }}</label>
          <Textarea id="after-sale-reason" v-model="reason" rows="3" maxlength="500" />
        </div>
        <div>
          <span class="mb-1.5 block text-xs font-medium text-muted-foreground">{{ t('admin.supply.afterSale.screenshots') }}</span>
          <FileInput multiple :accept="PROOF_ACCEPT" :button-text="t('admin.supply.entry.chooseProofs')" @change="(files) => (screenshots = Array.from(files ?? []))" />
          <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.supply.afterSale.screenshotHint') }}</p>
        </div>
        <div class="flex justify-end gap-2">
          <Button type="button" variant="outline" :disabled="submitting" @click="open = false">{{ t('admin.common.cancel') }}</Button>
          <Button type="submit" :disabled="submitting || !contactAt || !reason.trim() || screenshots.length === 0">{{ t('admin.common.confirm') }}</Button>
        </div>
      </form>
    </DialogScrollContent>
  </Dialog>
</template>
