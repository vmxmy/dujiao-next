import { useI18n } from 'vue-i18n'
import type { LocalizedText, SupplierProductLabel } from '../../api/supplier'
import { getLocalizedText } from '../../utils/resellerSiteConfig'
import { formatSkuSpecValues } from '../../utils/sku'
import { SYSTEM_REASON_EXPIRING } from '../../utils/supplierConsole'

/** 按当前语言显示模板字段名与商品规格。 */
export function useSupplierText() {
  const { t, locale } = useI18n()
  const supplierText = (value: LocalizedText | null) => getLocalizedText(value ?? {}, locale.value)
  const productLabel = (row: SupplierProductLabel) =>
    [supplierText(row.product_title), formatSkuSpecValues(row.sku_spec_values, locale.value)].filter(Boolean).join(' / ') || '-'
  const reasonText = (reason: string) => (reason === SYSTEM_REASON_EXPIRING ? t('supplierConsole.detail.expiring') : reason)
  return { supplierText, productLabel, reasonText }
}
