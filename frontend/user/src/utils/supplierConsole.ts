import type { SupplierItemStatus } from '../api/supplier'

export const PROOF_ACCEPT = 'image/jpeg,image/png,image/webp,application/pdf'

export const SUPPLIER_ITEM_STATUSES: SupplierItemStatus[] = ['pending', 'approved', 'rejected', 'withdrawn', 'delisted']

const TONES: Record<SupplierItemStatus, 'warning' | 'success' | 'neutral'> = {
  pending: 'warning',
  approved: 'success',
  rejected: 'neutral',
  withdrawn: 'neutral',
  delisted: 'neutral',
}

export const supplierStatusTone = (status: SupplierItemStatus) => TONES[status]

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
