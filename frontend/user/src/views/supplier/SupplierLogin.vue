<template>
  <div class="flex min-h-screen items-center justify-center bg-background px-4 py-16 text-foreground sm:px-6">
    <div class="w-full max-w-md">
      <div class="theme-float rounded-[22px] bg-card p-6 sm:rounded-[28px] sm:p-9">
        <div class="mb-7">
          <p class="text-[13px] font-semibold text-muted-foreground">{{ brandSiteName }}</p>
          <h1 class="mt-2 text-[28px] font-bold leading-tight tracking-tight">
            {{ step === 'totp' ? t('auth.login.totp.title') : t('supplierConsole.login.title') }}
          </h1>
          <p class="mt-2 text-sm text-muted-foreground">
            {{ step === 'totp' ? t('auth.login.totp.subtitle') : t('supplierConsole.login.subtitle') }}
          </p>
        </div>

        <form v-if="step === 'totp'" class="space-y-6" @submit.prevent="handleVerify2FA">
          <p class="rounded-2xl bg-secondary/60 px-4 py-2 text-center text-xs text-muted-foreground">
            {{ t('auth.login.totp.countdown', { seconds: challengeRemainingSeconds }) }}
          </p>
          <FormField v-if="totpMode === 'code'" :label="t('auth.login.totp.codeLabel')">
            <template #default="{ id }">
              <Input :id="id" v-model="totpCode" inputmode="numeric" autocomplete="one-time-code" maxlength="6" class="h-11 text-center tracking-[0.4em]" />
            </template>
          </FormField>
          <FormField v-else :label="t('auth.login.totp.recoveryLabel')">
            <template #default="{ id }">
              <Input :id="id" v-model="recoveryCode" autocomplete="off" class="h-11" :placeholder="t('auth.login.totp.recoveryPlaceholder')" />
            </template>
          </FormField>
          <Alert v-if="error" variant="destructive"><AlertDescription>{{ error }}</AlertDescription></Alert>
          <Button type="submit" :disabled="userAuthStore.loading" class="h-12 w-full rounded-full bg-foreground font-semibold text-background hover:bg-foreground/85">
            {{ userAuthStore.loading ? t('auth.login.totp.verifying') : t('auth.login.totp.submit') }}
          </Button>
          <div class="flex justify-between text-xs">
            <button type="button" class="text-muted-foreground hover:text-foreground" @click="cancel2FA">{{ t('auth.login.totp.cancel') }}</button>
            <button type="button" class="text-muted-foreground hover:text-foreground" @click="totpMode = totpMode === 'code' ? 'recovery' : 'code'">
              {{ totpMode === 'code' ? t('auth.login.totp.useRecovery') : t('auth.login.totp.useCode') }}
            </button>
          </div>
        </form>

        <form v-else class="space-y-6" novalidate @submit.prevent="handleLogin">
          <FormField :label="t('auth.login.emailLabel')" :error="formValidation.getError('email')">
            <template #default="{ id, hasError, describedBy }">
              <Input :id="id" v-model="email" type="email" autocomplete="username" class="h-11" :aria-invalid="hasError" :aria-describedby="describedBy" />
            </template>
          </FormField>
          <FormField :label="t('auth.login.passwordLabel')" :error="formValidation.getError('password')">
            <template #default="{ id, hasError, describedBy }">
              <Input :id="id" v-model="password" type="password" autocomplete="current-password" class="h-11" :aria-invalid="hasError" :aria-describedby="describedBy" />
            </template>
          </FormField>
          <div v-if="loginCaptchaEnabled">
            <p class="mb-2 text-xs font-semibold text-muted-foreground">{{ t('auth.common.captchaLabel') }}</p>
            <ImageCaptcha
              v-if="captchaProvider === 'image'"
              ref="imageCaptchaRef"
              v-model="captchaPayload"
              :disabled="userAuthStore.loading"
              @config-stale="handleCaptchaConfigStale"
            />
            <TurnstileCaptcha v-else-if="captchaProvider === 'turnstile'" ref="turnstileRef" v-model="turnstileToken" :site-key="turnstileSiteKey" />
          </div>
          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <label class="inline-flex items-center gap-2"><Checkbox v-model="rememberMe" />{{ t('auth.login.rememberMe') }}</label>
            <RouterLink v-if="emailVerificationEnabled" to="/auth/forgot" class="hover:text-foreground">{{ t('auth.login.forgot') }}</RouterLink>
          </div>
          <Alert v-if="error" variant="destructive"><AlertDescription>{{ error }}</AlertDescription></Alert>
          <Button type="submit" :disabled="userAuthStore.loading" class="h-12 w-full rounded-full bg-foreground font-semibold text-background hover:bg-foreground/85">
            {{ userAuthStore.loading ? t('auth.login.submitting') : t('auth.login.submit') }}
          </Button>
          <p class="text-center text-xs text-muted-foreground">{{ t('supplierConsole.login.accessHint') }}</p>
        </form>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import FormField from '../../components/FormField.vue'
import ImageCaptcha from '../../components/captcha/ImageCaptcha.vue'
import TurnstileCaptcha from '../../components/captcha/TurnstileCaptcha.vue'
import { useLogin } from '../../composables/useLogin'

const { t } = useI18n()
const {
  userAuthStore, brandSiteName, email, password, rememberMe, formValidation, error, handleLogin,
  step, totpMode, totpCode, recoveryCode, challengeRemainingSeconds, handleVerify2FA, cancel2FA,
  loginCaptchaEnabled, captchaProvider, captchaPayload, turnstileToken, turnstileSiteKey,
  imageCaptchaRef, turnstileRef, handleCaptchaConfigStale, emailVerificationEnabled,
} = useLogin({ defaultRedirect: '/supplier' })

// 模板字符串 ref 由 composable 使用，vue-tsc 不计为使用
void imageCaptchaRef
void turnstileRef
</script>
