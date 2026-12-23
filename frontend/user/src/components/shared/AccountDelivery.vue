<template>
  <div class="space-y-3">
    <Alert v-if="error" variant="destructive">
      <AlertDescription class="flex flex-wrap items-center justify-between gap-3">
        <span>{{ error }}</span>
        <Button type="button" variant="outline" size="sm" :disabled="loading" @click="load">{{ t('accountDelivery.retry') }}</Button>
      </AlertDescription>
    </Alert>
    <p v-else-if="loading" class="text-sm text-muted-foreground">{{ t('accountDelivery.loading') }}</p>

    <section v-for="(account, index) in accounts" :key="index" class="rounded-xl border bg-card p-4">
      <h4 class="text-sm font-semibold text-foreground">
        {{ t('accountDelivery.account', { type: label(account.account_type), index: index + 1, total: accounts.length }) }}
        <span v-if="account.status !== 'active'" class="ml-2 rounded-full border px-2 py-0.5 text-xs font-normal text-muted-foreground">{{ t(`accountDelivery.statuses.${account.status}`) }}</span>
      </h4>
      <p v-if="account.status !== 'active'" class="mt-2 text-sm text-muted-foreground">{{ t(`accountDelivery.closedHint.${account.status}`) }}</p>
      <dl v-else class="mt-2 divide-y text-sm">
        <div v-for="field in account.fields" :key="field.key" class="grid grid-cols-1 gap-1 py-2.5 sm:grid-cols-[9rem_1fr_auto] sm:items-center sm:gap-3">
          <dt class="text-muted-foreground">{{ label(field.labels) }}</dt>
          <dd class="min-w-0 break-all font-mono text-[13px] text-foreground">
            <a v-if="field.type === 'url'" :href="field.value" target="_blank" rel="noopener noreferrer" class="underline underline-offset-2">{{ field.value }}</a>
            <template v-else>{{ isHidden(index, field) ? HIDDEN_VALUE : field.value }}</template>
          </dd>
          <dd class="flex gap-1.5">
            <Button v-if="field.sensitive" type="button" variant="outline" size="sm" :aria-label="`${isHidden(index, field) ? t('accountDelivery.show') : t('accountDelivery.hide')} ${label(field.labels)}`" @click="toggle(index, field)">
              {{ isHidden(index, field) ? t('accountDelivery.show') : t('accountDelivery.hide') }}
            </Button>
            <Button type="button" variant="outline" size="sm" :aria-label="`${t('accountDelivery.copy')} ${label(field.labels)}`" @click="copy(index, field)">
              {{ copiedKey === fieldKey(index, field) ? t('orderDetail.fulfillmentCopied') : t('accountDelivery.copy') }}
            </Button>
          </dd>
        </div>
      </dl>
    </section>
    <AccountWarrantyNotice v-if="accounts.some((account) => account.status === 'active')" />
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { guestOrderAPI, userOrderAPI, type DeliveredAccount, type DeliveredField, type OrderAccounts } from '../../api/order'
import { toast } from '../../composables/useToast'
import { copyText } from '../../utils/clipboard'
import { loadGuestOrderAuth } from '../../utils/guestOrderAuth'
import { getLocalizedText } from '../../utils/resellerSiteConfig'
import AccountWarrantyNotice from './AccountWarrantyNotice.vue'

const HIDDEN_VALUE = '••••••••'

const props = defineProps<{ orderNo: string }>()

const { t, locale } = useI18n()
const route = useRoute()

const accounts = ref<DeliveredAccount[]>([])
const loading = ref(false)
const error = ref('')
const shownKeys = ref<string[]>([])
const copiedKey = ref('')

const label = (value: Record<string, string>) => getLocalizedText(value, locale.value)
const fieldKey = (index: number, field: DeliveredField) => `${index}:${field.key}`
const isHidden = (index: number, field: DeliveredField) => field.sensitive && !shownKeys.value.includes(fieldKey(index, field))

const toggle = (index: number, field: DeliveredField) => {
  const key = fieldKey(index, field)
  shownKeys.value = shownKeys.value.includes(key) ? shownKeys.value.filter((entry) => entry !== key) : [...shownKeys.value, key]
}

const copy = async (index: number, field: DeliveredField) => {
  try {
    await copyText(field.value)
    copiedKey.value = fieldKey(index, field)
  } catch {
    toast.error(t('accountDelivery.copyFailed'))
  }
}

const load = async () => {
  loading.value = true
  error.value = ''
  try {
    const isGuest = route.path.startsWith('/guest/')
    const response = isGuest
      ? await guestOrderAPI.accounts(props.orderNo, { ...loadGuestOrderAuth() })
      : await userOrderAPI.accounts(props.orderNo)
    accounts.value = ((response.data.data as OrderAccounts[]) ?? []).flatMap((group) => group.accounts)
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t('common.api.requestFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
