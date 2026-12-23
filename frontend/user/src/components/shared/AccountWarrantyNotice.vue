<template>
  <div role="note" class="flex gap-3 rounded-xl border border-amber-300 bg-amber-50 p-4 text-sm leading-relaxed text-amber-900 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200">
    <ShieldAlert class="mt-0.5 h-5 w-5 shrink-0" aria-hidden="true" />
    <div>
      <p class="font-semibold">{{ t('accountDelivery.warrantyTitle') }}</p>
      <p class="mt-1">{{ t('accountDelivery.warranty') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ShieldAlert } from 'lucide-vue-next'

const { t } = useI18n()
</script>
