import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, type App } from 'vue'
import { adminAPI } from '@/api/admin'
import i18n from '@/i18n'
import { useAdminAuthStore } from '@/stores/auth'
import Orders from './Orders.vue'

vi.mock('vue-router', () => ({ useRoute: () => ({ query: { order_id: '1' } }) }))
vi.mock('@/api/admin', () => ({
  adminAPI: { getOrders: vi.fn(), getOrder: vi.fn(), getSettings: vi.fn(), getProcurementOrders: vi.fn() },
}))

const SUPPORT_PERMISSIONS = ['GET:/admin/orders', 'GET:/admin/orders/:id', 'POST:/admin/fulfillments']
const FINANCE_PERMISSIONS = [
  'GET:/admin/orders', 'GET:/admin/orders/:id', 'PATCH:/admin/orders/:id',
  'POST:/admin/orders/:id/refund-to-wallet', 'POST:/admin/orders/:id/manual-refund', 'POST:/admin/orders/:id/manual-confirm-payment',
]
const DAY_MS = 24 * 60 * 60 * 1000
const t = i18n.global.t
const order = {
  id: 1, order_no: 'QA000001', user_id: 1, status: 'paid', currency: 'CNY',
  total_amount: '100.00', refunded_amount: '0.00',
  paid_at: new Date().toISOString(), created_at: new Date().toISOString(),
}

let app: App | undefined
let root: HTMLDivElement

const buttonLabels = () => [...document.body.querySelectorAll('button')].map((button) => button.textContent?.trim())

const openOrderDetail = async (auth: { isSuper: boolean; permissions: string[] }) => {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAdminAuthStore().$patch(auth)
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp(Orders).use(pinia).use(i18n)
  app.mount(root)
  await vi.waitFor(() => expect(document.body.textContent).toContain(t('admin.orders.detailPayments')))
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(adminAPI.getOrders).mockResolvedValue({ data: { data: [] } } as never)
  vi.mocked(adminAPI.getOrder).mockResolvedValue({ data: { data: { ...order, max_refund_days: 30 } } } as never)
  vi.mocked(adminAPI.getProcurementOrders).mockResolvedValue({ data: { data: [{ id: 9, status: 'accepted' }] } } as never)
})

afterEach(() => {
  app?.unmount()
  app = undefined
  root?.remove()
})

describe('订单详情按权限加载', () => {
  it('客服不请求无权访问的设置与采购单，也看不到退款处理', async () => {
    await openOrderDetail({ isSuper: false, permissions: SUPPORT_PERMISSIONS })

    expect(adminAPI.getSettings).not.toHaveBeenCalled()
    expect(adminAPI.getProcurementOrders).not.toHaveBeenCalled()
    expect(document.body.textContent).not.toContain(t('admin.orders.refundCardTitle'))
  })

  it('超级管理员仍能看到关联采购单与退款处理', async () => {
    await openOrderDetail({ isSuper: true, permissions: [] })

    expect(document.body.textContent).toContain(t('orderDetail.procurementTitle'))
    expect(document.body.textContent).toContain(t('admin.orders.refundCardTitle'))
  })

  it.each([
    { auth: { isSuper: false, permissions: SUPPORT_PERMISSIONS }, visible: false },
    { auth: { isSuper: false, permissions: FINANCE_PERMISSIONS }, visible: true },
  ])('人工确认支付与更新状态只给有权限的管理员：$visible', async ({ auth, visible }) => {
    const pending = { ...order, status: 'pending_payment', paid_at: undefined }
    vi.mocked(adminAPI.getOrders).mockResolvedValue({ data: { data: [pending, { ...order, id: 2, status: 'delivered' }] } } as never)
    vi.mocked(adminAPI.getOrder).mockResolvedValue({ data: { data: pending } } as never)
    await openOrderDetail(auth)

    expect(document.body.textContent?.includes(t('admin.orders.manualConfirmTitle'))).toBe(visible)
    expect(buttonLabels().includes(t('admin.orders.update'))).toBe(visible)
    expect(buttonLabels().includes(t('admin.orders.markCompleted'))).toBe(visible)
  })

  it.each([
    { auth: { isSuper: false, permissions: SUPPORT_PERMISSIONS }, visible: true },
    { auth: { isSuper: false, permissions: FINANCE_PERMISSIONS }, visible: false },
  ])('交付录入只给有权限的管理员：$visible', async ({ auth, visible }) => {
    const paid = { ...order, id: 2 }
    const parent = { ...order, children: [{ ...order, id: 3, parent_id: 1, items: [{ id: 1, fulfillment_type: 'manual' }] }] }
    vi.mocked(adminAPI.getOrders).mockResolvedValue({ data: { data: [paid] } } as never)
    vi.mocked(adminAPI.getOrder).mockResolvedValue({ data: { data: parent } } as never)
    await openOrderDetail(auth)

    const buttons = buttonLabels().filter((label) => label === t('admin.orders.fulfillmentCreate'))
    expect(buttons).toHaveLength(visible ? 2 : 0)
  })

  it.each([
    { maxRefundDays: 0, paidDaysAgo: 400, refundable: true },
    { maxRefundDays: 60, paidDaysAgo: 45, refundable: true },
    { maxRefundDays: 7, paidDaysAgo: 10, refundable: false },
  ])('财务按实际退款天数 $maxRefundDays 判断 $paidDaysAgo 天前的订单', async ({ maxRefundDays, paidDaysAgo, refundable }) => {
    vi.mocked(adminAPI.getOrder).mockResolvedValue({
      data: { data: { ...order, paid_at: new Date(Date.now() - paidDaysAgo * DAY_MS).toISOString(), max_refund_days: maxRefundDays } },
    } as never)
    await openOrderDetail({ isSuper: false, permissions: FINANCE_PERMISSIONS })

    expect(document.body.textContent?.includes(t('admin.orders.refundCardTitle'))).toBe(refundable)
  })
})
