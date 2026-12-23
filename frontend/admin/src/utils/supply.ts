import type { AfterSaleStatus } from '@/api/accountAfterSale'
import type { PayableStatus } from '@/api/supplierSettlement'
import type { SupplyField, SupplyItem, SupplyItemInput, SupplyItemStatus, SupplySaleStatus } from '@/api/supply'

export const PROOF_ACCEPT = 'image/jpeg,image/png,image/webp,application/pdf'

const STATUS_CLASSES: Record<SupplyItemStatus, string> = {
  pending: 'text-amber-700 border-amber-200 bg-amber-50 dark:text-amber-300 dark:border-amber-900/40 dark:bg-amber-950/20',
  approved: 'text-emerald-700 border-emerald-200 bg-emerald-50 dark:text-emerald-300 dark:border-emerald-900/60 dark:bg-emerald-950/30',
  rejected: 'text-destructive border-destructive/30 bg-destructive/5 dark:text-red-300 dark:border-red-900/60 dark:bg-red-950/30',
  withdrawn: 'text-muted-foreground border-border bg-muted/30',
  delisted: 'text-muted-foreground border-border bg-muted/30',
}

export const supplyStatusClass = (status: SupplyItemStatus) => STATUS_CLASSES[status]

export const SUPPLY_SALE_STATUSES: SupplySaleStatus[] = ['unlisted', 'on_sale', 'reserved', 'pending_delist', 'sold']

const SALE_STATUS_CLASSES: Record<SupplySaleStatus, string> = {
  unlisted: STATUS_CLASSES.pending,
  on_sale: STATUS_CLASSES.approved,
  reserved: STATUS_CLASSES.pending,
  pending_delist: STATUS_CLASSES.pending,
  sold: STATUS_CLASSES.delisted,
}

const AFTER_SALE_STATUS_CLASSES: Record<AfterSaleStatus, string> = {
  open: STATUS_CLASSES.pending,
  replaced: STATUS_CLASSES.approved,
  refunded: STATUS_CLASSES.approved,
  rejected: STATUS_CLASSES.delisted,
}
export const afterSaleStatusClass = (status: AfterSaleStatus) => AFTER_SALE_STATUS_CLASSES[status]

const PAYABLE_STATUS_CLASSES: Record<PayableStatus, string> = {
  unpaid: STATUS_CLASSES.pending,
  paid: STATUS_CLASSES.approved,
  voided: STATUS_CLASSES.delisted,
  owed: STATUS_CLASSES.rejected,
}
export const payableStatusClass = (status: PayableStatus) => PAYABLE_STATUS_CLASSES[status]

type StatusSource = Pick<SupplyItem, 'status' | 'sale_status'>

/** 已通过的号显示售卖状态，其余显示审核状态。 */
export const supplyItemStatusKey = (item: StatusSource) =>
  item.sale_status ? `admin.supply.saleStatuses.${item.sale_status}` : `admin.supply.statuses.${item.status}`

export const supplyItemStatusClass = (item: StatusSource) =>
  item.sale_status ? SALE_STATUS_CLASSES[item.sale_status] : STATUS_CLASSES[item.status]

/** 系统写入的原因用固定代码保存，显示时换成当前语言。 */
export const supplyReasonText = (reason: string, t: (key: string) => string) =>
  reason === 'system:expiring' ? t('admin.supply.items.expiring') : reason

export const supplyInputType = (field: SupplyField) => (field.type === 'date' ? 'date' : 'text')

/** 取某个角色的打码值，列表页用它显示登录账号与到期日。 */
export const maskedByKey = (masked: Record<string, string> | undefined, key: string) => masked?.[key] || '-'

/** 编辑时只提交动过的字段：留空表示不改，勾选清空才发送空串。 */
export const changedValues = (values: Record<string, string>, cleared: string[]): SupplyItemInput['values'] => ({
  ...Object.fromEntries(Object.entries(values).filter(([, value]) => value !== '')),
  ...Object.fromEntries(cleared.map((key) => [key, ''])),
})

export type ProofUploader = (file: File) => Promise<number>

/** 逐个上传凭证并返回「文件名 → 凭证 ID」。同一个 File 只传一次，修正表格后重试不会重复上传。 */
export const createProofUploads = (upload: ProofUploader) => {
  const uploaded = new WeakMap<File, number>()
  return async (files: File[], onProgress?: (done: number) => void) => {
    const ids: Record<string, number> = {}
    for (const [index, file] of files.entries()) {
      const id = uploaded.get(file) ?? (await upload(file))
      uploaded.set(file, id)
      ids[file.name] = id
      onProgress?.(index + 1)
    }
    return ids
  }
}
