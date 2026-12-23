import { api } from './client'
import type { LocalizedText } from './supply'

export type PayableStatus = 'unpaid' | 'paid' | 'voided' | 'owed'
export const PAYABLE_STATUSES: PayableStatus[] = ['unpaid', 'paid', 'voided', 'owed']
export const PAYMENT_METHODS = ['bank_transfer', 'alipay', 'wechat', 'crypto', 'other'] as const

export interface SupplierBalance {
  supplier_id: number
  supplier_name: string
  status: 'active' | 'disabled'
  is_self: boolean
  payable: string
  debt: string
  paid: string
}

export interface SupplierPayable {
  id: number
  item_id: number
  login_account: string
  account_type: LocalizedText
  product_title: LocalizedText | null
  sku_spec_values: Record<string, string> | null
  amount: string
  status: PayableStatus
  cause: '' | 'after_sale' | 'violation'
  reason: string
  withdrawn_at: string | null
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
  payable_ids: number[] | null
  note: string
  admin_id: number
  created_at: string
}

export interface SupplierPaymentInput {
  supplier_id: number
  payable_ids: number[]
  gross_amount: string
  offset_amount: string
  paid_amount: string
  method: string
  reference: string
  paid_at: string
  note: string
}

export const supplierSettlementAPI = {
  balances: (params?: Record<string, unknown>) => api.get('/admin/supplier-settlements/balances', { params }),
  payables: (params: Record<string, unknown>) => api.get('/admin/supplier-settlements/payables', { params }),
  payments: (params: Record<string, unknown>) => api.get('/admin/supplier-settlements/payments', { params }),
  pay: (data: SupplierPaymentInput) => api.post('/admin/supplier-settlements/payments', data),
  reverse: (id: number, reason: string) => api.post(`/admin/supplier-settlements/payments/${id}/reverse`, { reason }),
}
