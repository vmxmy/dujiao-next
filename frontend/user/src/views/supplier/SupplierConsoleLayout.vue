<template>
  <div class="reseller-console flex min-h-screen flex-col bg-background">
    <ResellerConsoleTopbar :title="currentTitle" :nav-groups="navGroups" root-path="/supplier" logout-redirect="/supplier/login" />

    <div class="mx-auto flex w-full max-w-7xl flex-1 gap-6 lg:px-6 lg:py-6">
      <aside class="hidden w-60 shrink-0 lg:block">
        <nav class="theme-float sticky top-20 space-y-1 rounded-[28px] bg-card p-2">
          <RouterLink
            v-for="item in navGroups[0]!.items"
            :key="item.to"
            :to="item.to"
            class="flex h-10 items-center gap-2.5 rounded-[14px] px-4 text-sm font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-foreground"
            :class="isActive(item.to) ? 'bg-foreground font-semibold text-background' : 'text-muted-foreground hover:bg-secondary hover:text-foreground'"
            :aria-current="isActive(item.to) ? 'page' : undefined"
          >
            <component :is="item.icon" class="h-5 w-5 shrink-0" />
            <span class="truncate">{{ item.label }}</span>
          </RouterLink>
        </nav>
      </aside>

      <main class="min-w-0 flex-1 px-4 py-6 lg:px-0 lg:py-0">
        <ResellerPageState v-if="loading" loading :title="t('resellerConsole.common.loading')" />
        <ResellerPageState v-else-if="accessError" :title="t('supplierConsole.noAccess')" :description="accessError" :icon="ShieldAlert">
          <Button variant="outline" @click="userAuthStore.logout('/supplier/login')">{{ t('supplierConsole.switchAccount') }}</Button>
        </ResellerPageState>
        <RouterView v-else />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { FilePlus2, Layers, ListChecks, ReceiptText, ShieldAlert } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { supplierAPI } from '../../api/supplier'
import ResellerConsoleTopbar from '../../components/reseller-console/ResellerConsoleTopbar.vue'
import ResellerPageState from '../../components/reseller-console/ResellerPageState.vue'
import { useUserAuthStore } from '../../stores/userAuth'

const { t } = useI18n()
const route = useRoute()
const userAuthStore = useUserAuthStore()
const loading = ref(true)
const accessError = ref('')
const supplierName = ref('')

const navGroups = computed(() => [
  {
    key: 'supply',
    title: supplierName.value || t('supplierConsole.title'),
    items: [
      { to: '/supplier', label: t('supplierConsole.nav.items'), icon: ListChecks },
      { to: '/supplier/submit', label: t('supplierConsole.nav.submit'), icon: FilePlus2 },
      { to: '/supplier/batches', label: t('supplierConsole.nav.batches'), icon: Layers },
      { to: '/supplier/settlement', label: t('supplierConsole.nav.settlement'), icon: ReceiptText },
    ],
  },
])

const isActive = (path: string) =>
  path === '/supplier' ? route.path === path || route.path.startsWith('/supplier/items/') : route.path === path
const currentTitle = computed(() => supplierName.value || t('supplierConsole.title'))

onMounted(async () => {
  try {
    supplierName.value = String((await supplierAPI.profile()).data.data?.name ?? '')
  } catch (error) {
    accessError.value = error instanceof Error ? error.message : t('common.api.requestFailed')
  } finally {
    loading.value = false
  }
})
</script>
