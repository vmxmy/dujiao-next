import { userApi } from './client'

export type LocalizedText = Record<string, string>

export interface SupplierField {
    key: string
    type: 'text' | 'email' | 'password' | 'url' | 'proxy' | 'date'
    required: boolean
    required_with?: string
    max_length: number
    labels: LocalizedText
}

export interface SupplierAccountType {
    code: string
    version: number
    name: LocalizedText
    fields: SupplierField[]
}

export interface SupplierProductLabel {
    product_title: LocalizedText | null
    sku_spec_values: Record<string, unknown> | null
}

export interface SupplierSpec extends SupplierProductLabel {
    id: number
    account_type: SupplierAccountType
}

export type SupplierItemStatus = 'pending' | 'approved' | 'rejected' | 'withdrawn' | 'delisted'

/** 只有已通过的号才有售卖状态，由平台库存推导。 */
export type SupplierSaleStatus = 'unlisted' | 'on_sale' | 'reserved' | 'pending_delist' | 'sold'

export interface SupplierItem extends SupplierProductLabel {
    id: number
    batch_id: number
    status: SupplierItemStatus
    sale_status: SupplierSaleStatus | ''
    /** 售出后的结果；换号或质保退款的号不计入应结。 */
    delivery_status: '' | 'active' | 'replaced' | 'refunded'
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

export interface SupplierItemDetail extends SupplierItem {
    account_type: SupplierAccountType
}

export interface SupplierBatch extends SupplierProductLabel {
    id: number
    source: 'manual' | 'csv'
    item_count: number
    status_counts: Partial<Record<SupplierItemStatus, number>> | null
    created_at: string
}

export interface SupplierRowError {
    row: number
    field: string
    code: string
    message: string
}

export interface SupplierItemInput {
    values: Record<string, string>
    supply_price: string
    payment_proof_id: number
}

export interface SupplierBalance {
    payable: string
    debt: string
    paid: string
}

export type SupplierPayableStatus = 'unpaid' | 'paid' | 'voided' | 'owed'

export interface SupplierPayable extends SupplierProductLabel {
    id: number
    item_id: number
    login_account: string
    amount: string
    status: SupplierPayableStatus
    cause: '' | 'after_sale' | 'violation'
    reason: string
    created_at: string
}

export interface SupplierPayment {
    id: number
    reverses_id: number | null
    reversed: boolean
    gross_amount: string
    offset_amount: string
    paid_amount: string
    method: string
    reference: string
    paid_at: string
}

const formWithFile = (file: File) => {
    const form = new FormData()
    form.append('file', file)
    return form
}

export const supplierAPI = {
    profile: () => userApi.get('/supplier/profile'),
    specs: () => userApi.get('/supplier/specs'),
    importTemplate: (specId: number) => userApi.get(`/supplier/specs/${specId}/import-template`, { blob: true }),
    batches: (params?: Record<string, unknown>) => userApi.get('/supplier/batches', { params }),
    submit: (data: { spec_id: number; source_declared: boolean; items: SupplierItemInput[] }) => userApi.post('/supplier/batches', data),
    importBatch: (data: { specId: number; sourceDeclared: boolean; file: File; proofs: Record<string, number> }) => {
        const form = formWithFile(data.file)
        form.append('spec_id', String(data.specId))
        form.append('source_declared', String(data.sourceDeclared))
        form.append('proofs', JSON.stringify(data.proofs))
        return userApi.post('/supplier/batches/import', form)
    },
    items: (params?: Record<string, unknown>) => userApi.get('/supplier/items', { params }),
    item: (id: number) => userApi.get(`/supplier/items/${id}`),
    updateItem: (id: number, data: SupplierItemInput & { revision: number }) => userApi.put(`/supplier/items/${id}`, data),
    withdrawItem: (id: number) => userApi.post(`/supplier/items/${id}/withdraw`),
    requestDelist: (id: number, reason: string) => userApi.post(`/supplier/items/${id}/delist-request`, { reason }),
    uploadProof: (file: File) => userApi.post('/supplier/payment-proofs', formWithFile(file)),
    balance: () => userApi.get('/supplier/balance'),
    payables: (params?: Record<string, unknown>) => userApi.get('/supplier/payables', { params }),
    payments: (params?: Record<string, unknown>) => userApi.get('/supplier/payments', { params }),
    proof: (id: number) => userApi.get(`/supplier/payment-proofs/${id}`, { blob: true }),
}
