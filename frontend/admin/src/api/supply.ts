import { api } from './client'

export type LocalizedText = Record<string, string>

export interface SupplyField {
  key: string
  type: 'text' | 'email' | 'password' | 'url' | 'proxy' | 'date'
  role?: string
  required: boolean
  required_with?: string
  max_length: number
  mask: string
  labels: LocalizedText
}

export interface SupplyAccountType {
  id: number
  code: string
  version: number
  name: LocalizedText
  fields: SupplyField[]
}

interface SupplyProductLabel {
  product_title: LocalizedText | null
  sku_spec_values: Record<string, string> | null
}

export interface SupplySupplier {
  id: number
  user_id: number | null
  user_email: string
  is_self: boolean
  name: string
  status: 'active' | 'disabled'
  note: string
  created_at: string
}

export interface SupplySpec extends SupplyProductLabel {
  id: number
  product_id: number
  sku_id: number
  account_type_code: string
  enabled: boolean
  delist_days: number
  available: boolean
  account_type: SupplyAccountType | null
}

export type SupplyItemStatus = 'pending' | 'approved' | 'rejected' | 'withdrawn' | 'delisted'

/** 只有已通过的号才有售卖状态，由卡密库存推导。 */
export type SupplySaleStatus = 'unlisted' | 'on_sale' | 'reserved' | 'pending_delist' | 'sold'

export const VIOLATION_KINDS = ['stolen_account', 'stolen_payment', 'fake_proof'] as const
export type ViolationKind = (typeof VIOLATION_KINDS)[number]

export interface SupplyViolation {
  kind: ViolationKind
  reason: string
  basis: string
  admin_id: number
  created_at: string
  revoked_by: number | null
  revoked_at: string | null
  revoke_reason: string
}

export interface SupplyViolationInput {
  kind: ViolationKind
  reason: string
  basis: string
}

export interface SupplyBatch extends SupplyProductLabel {
  id: number
  supplier_id: number
  supplier_name: string
  source: 'manual' | 'csv'
  item_count: number
  status_counts: Partial<Record<SupplyItemStatus, number>> | null
  created_at: string
}

export interface SupplyItem extends SupplyProductLabel {
  id: number
  batch_id: number
  supplier_id: number
  supplier_name: string
  is_self: boolean
  status: SupplyItemStatus
  sale_status: SupplySaleStatus | ''
  delivery_status: '' | 'active' | 'replaced' | 'refunded'
  refund_kind: '' | 'warranty' | 'goodwill' | 'prior'
  violation: SupplyViolation | null
  purged_at: string | null
  revision: number
  masked_fields: Record<string, string>
  supply_price: string
  payment_proof_id: number
  status_reason: string
  delist_requested_at: string | null
  delist_request_reason: string
  delist_dismiss_reason: string
  created_at: string
}

export interface SupplyHistoryEntry {
  item_id: number
  supplier_name: string
  status: SupplyItemStatus
  status_reason: string
  updated_at: string
}

export interface SupplyItemDetail extends SupplyItem {
  account_type: SupplyAccountType
  required_checks: string[]
  history: SupplyHistoryEntry[]
  /** 含已撤销的违规记录。 */
  violation_history: (SupplyViolation & { id: number })[]
}

/** pending 是仍被订单占用、记为待下架的数量。 */
export interface SupplyDelistResult {
  delisted: number
  pending: number
}

export interface SupplyViolationResult extends SupplyDelistResult {
  marked: number
  voided: number
  owed: number
}

export interface SupplyPublishResult {
  published: number
  failures: { id: number; message: string }[]
}

export interface SupplyRowError {
  row: number
  field: string
  code: string
  message: string
}

export interface SupplySubmitResult {
  batch_id: number
  errors: SupplyRowError[]
}

export interface SupplyItemInput {
  values: Record<string, string>
  supply_price: string
  payment_proof_id: number
}

export interface CredentialAccessLog {
  id: number
  item_id: number
  supplier_id: number
  admin_id: number
  admin_username: string
  reason: string
  client_ip: string
  created_at: string
}

const formWithFile = (file: File) => {
  const form = new FormData()
  form.append('file', file)
  return form
}

export const supplyAPI = {
  accountTypes: () => api.get('/admin/supply/account-types'),
  suppliers: (params?: Record<string, unknown>) => api.get('/admin/supply/suppliers', { params }),
  createSupplier: (data: { user_email: string; name: string; note: string }) => api.post('/admin/supply/suppliers', data),
  updateSupplier: (id: number, data: { name: string; note: string }) => api.put(`/admin/supply/suppliers/${id}`, data),
  disableSupplier: (id: number, reason: string) => api.post(`/admin/supply/suppliers/${id}/disable`, { reason }),
  enableSupplier: (id: number) => api.post(`/admin/supply/suppliers/${id}/enable`),
  specs: () => api.get('/admin/supply/specs'),
  createSpec: (data: { product_id: number; sku_id: number; account_type_code: string; enabled: boolean; delist_days: number }) =>
    api.post('/admin/supply/specs', data),
  updateSpec: (id: number, data: { account_type_code: string; enabled: boolean; delist_days?: number }) => api.put(`/admin/supply/specs/${id}`, data),
  importTemplate: (specId: number) => api.get(`/admin/supply/specs/${specId}/import-template`, { blob: true }),
  batches: (params?: Record<string, unknown>) => api.get('/admin/supply/batches', { params }),
  submitSelfBatch: (data: { spec_id: number; source_declared: boolean; items: SupplyItemInput[] }) =>
    api.post('/admin/supply/batches', data),
  importSelfBatch: (data: { specId: number; sourceDeclared: boolean; file: File; proofs: Record<string, number> }) => {
    const form = formWithFile(data.file)
    form.append('spec_id', String(data.specId))
    form.append('source_declared', String(data.sourceDeclared))
    form.append('proofs', JSON.stringify(data.proofs))
    return api.post('/admin/supply/batches/import', form)
  },
  delistBatch: (id: number, reason: string) => api.post(`/admin/supply/batches/${id}/delist`, { reason }),
  markBatchViolation: (id: number, data: SupplyViolationInput) => api.post(`/admin/supply/batches/${id}/violation`, data),
  markItemViolation: (id: number, data: SupplyViolationInput) => api.post(`/admin/supply/items/${id}/violation`, data),
  revokeViolation: (id: number, reason: string) => api.post(`/admin/supply/items/${id}/revoke-violation`, { reason }),
  items: (params?: Record<string, unknown>) => api.get('/admin/supply/items', { params }),
  publishItems: (ids: number[]) => api.post('/admin/supply/items/publish', { ids }),
  item: (id: number) => api.get(`/admin/supply/items/${id}`),
  updateSelfItem: (id: number, data: SupplyItemInput & { revision: number }) => api.put(`/admin/supply/items/${id}`, data),
  withdrawSelfItem: (id: number) => api.post(`/admin/supply/items/${id}/withdraw`),
  approveItem: (id: number, data: { revision: number; supply_price: string; handover_checks: string[] }) =>
    api.post(`/admin/supply/items/${id}/approve`, data),
  rejectItem: (id: number, data: { revision: number; reason: string }) => api.post(`/admin/supply/items/${id}/reject`, data),
  delistItem: (id: number, reason: string) => api.post(`/admin/supply/items/${id}/delist`, { reason }),
  dismissDelistRequest: (id: number, reason: string) => api.post(`/admin/supply/items/${id}/dismiss-delist-request`, { reason }),
  revealItem: (id: number, reason: string) => api.post(`/admin/supply/items/${id}/reveal`, { reason }),
  uploadSelfProof: (file: File) => api.post('/admin/supply/payment-proofs', formWithFile(file)),
  proof: (id: number) => api.get(`/admin/supply/payment-proofs/${id}`, { blob: true }),
  accessLogs: (params?: Record<string, unknown>) => api.get('/admin/supply/access-logs', { params }),
}
