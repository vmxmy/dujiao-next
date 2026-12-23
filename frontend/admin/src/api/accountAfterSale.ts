import { api } from './client'
import type { LocalizedText } from './supply'

export type AfterSaleStatus = 'open' | 'replaced' | 'refunded' | 'rejected'
export type AccountRefundKind = 'warranty' | 'goodwill' | 'prior'

export interface AccountItemSummary {
  item_id: number
  supplier_id: number
  supplier_name: string
  account_type: LocalizedText
  login_account: string
  product_title: LocalizedText | null
  sku_spec_values: Record<string, string> | null
}

export interface AccountAfterSale {
  id: number
  delivery_id: number
  order_id: number
  order_no: string
  parent_order_id: number | null
  is_guest: boolean
  currency: string
  item: AccountItemSummary
  first_contact_at: string
  delivered_at: string
  in_warranty: boolean
  reason: string
  status: AfterSaleStatus
  created_by: number
  created_at: string
  resolution: string
  resolved_by: number | null
  resolved_at: string | null
  refund_kind: AccountRefundKind | ''
  refund_amount: string | null
}

export interface AccountAfterSaleDetail extends AccountAfterSale {
  is_replacement: boolean
  replacement_stock: number
  refundable_amount: string
  screenshot_ids: number[]
  replacement: AccountItemSummary | null
}

export const accountAfterSaleAPI = {
  list: (params?: Record<string, unknown>) => api.get('/admin/account-after-sales', { params }),
  get: (id: number) => api.get(`/admin/account-after-sales/${id}`),
  register: (data: { deliveryId: number; firstContactAt: string; reason: string; screenshots: File[] }) => {
    const form = new FormData()
    form.append('delivery_id', String(data.deliveryId))
    form.append('first_contact_at', data.firstContactAt)
    form.append('reason', data.reason)
    data.screenshots.forEach((file) => form.append('file', file))
    return api.post('/admin/account-after-sales', form)
  },
  screenshot: (id: number, screenshotId: number) => api.get(`/admin/account-after-sales/${id}/screenshots/${screenshotId}`, { blob: true }),
  replace: (id: number, reason: string) => api.post(`/admin/account-after-sales/${id}/replace`, { reason }),
  refund: (id: number, kind: AccountRefundKind, reason: string) => api.post(`/admin/account-after-sales/${id}/refund`, { kind, reason }),
  reject: (id: number, reason: string) => api.post(`/admin/account-after-sales/${id}/reject`, { reason }),
  redeliver: (orderId: number, reason: string) => api.post(`/admin/orders/${orderId}/redeliver-accounts`, { reason }),
}
