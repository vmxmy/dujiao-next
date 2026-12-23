import type { SupplierItem, SupplierItemStatus, SupplierPayableStatus, SupplierSaleStatus } from '../api/supplier'

export const PROOF_ACCEPT = 'image/jpeg,image/png,image/webp,application/pdf'

export const SUPPLIER_ITEM_STATUSES: SupplierItemStatus[] = ['pending', 'approved', 'rejected', 'withdrawn', 'delisted']

const TONES: Record<SupplierItemStatus, 'warning' | 'success' | 'neutral'> = {
  pending: 'warning',
  approved: 'success',
  rejected: 'neutral',
  withdrawn: 'neutral',
  delisted: 'neutral',
}

export const SUPPLIER_SALE_STATUSES: SupplierSaleStatus[] = ['unlisted', 'on_sale', 'reserved', 'pending_delist', 'sold']

const SALE_TONES: Record<SupplierSaleStatus, 'warning' | 'success' | 'neutral'> = {
  unlisted: 'warning',
  on_sale: 'success',
  reserved: 'warning',
  pending_delist: 'warning',
  sold: 'neutral',
}

export const SUPPLIER_PAYABLE_STATUSES: SupplierPayableStatus[] = ['unpaid', 'paid', 'voided', 'owed']
export const SUPPLIER_PAYABLE_TONES: Record<SupplierPayableStatus, 'warning' | 'success' | 'neutral'> = {
  unpaid: 'warning',
  paid: 'success',
  voided: 'neutral',
  owed: 'warning',
}

type StatusSource = Pick<SupplierItem, 'status' | 'sale_status'> & Partial<Pick<SupplierItem, 'delivery_status'>>

export const supplierStatusTone = (item: StatusSource) => (item.sale_status ? SALE_TONES[item.sale_status] : TONES[item.status])

/** 已通过的号显示售卖状态，其余显示审核状态；售出后换号或质保退款的单独标明。 */
export const supplierStatusKey = (item: StatusSource) => {
  if (item.delivery_status === 'replaced' || item.delivery_status === 'refunded') return `supplierConsole.deliveryStatuses.${item.delivery_status}`
  return item.sale_status ? `supplierConsole.saleStatuses.${item.sale_status}` : `supplierConsole.statuses.${item.status}`
}

/** 供应商还能申请下架的号：在售、被占用或等待上架。 */
export const canRequestDelist = (item: Pick<SupplierItem, 'sale_status' | 'delist_requested_at'>) =>
  ['unlisted', 'on_sale', 'reserved'].includes(item.sale_status) && !item.delist_requested_at

/** 系统写入的原因用固定代码保存，显示时换成当前语言。 */
export const SYSTEM_REASON_EXPIRING = 'system:expiring'

/** 编辑时只提交动过的字段：留空表示不改，标记清空才发送空串。 */
export const changedValues = (values: Record<string, string>, cleared: string[]): Record<string, string> => ({
  ...Object.fromEntries(Object.entries(values).filter(([, value]) => value !== '')),
  ...Object.fromEntries(cleared.map((key) => [key, ''])),
})

/** 逐个上传凭证并返回「文件名 → 凭证 ID」。同一个 File 只传一次，修正表格后重试不会重复上传。 */
export const createProofUploads = (upload: (file: File) => Promise<number>) => {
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
