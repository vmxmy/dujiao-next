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
const t = i18n.global.t
const order = {
  id: 1, order_no: 'QA000001', user_id: 1, status: 'paid', currency: 'CNY',
  total_amount: '100.00', refunded_amount: '0.00',
  paid_at: new Date().toISOString(), created_at: new Date().toISOString(),
}

let app: App | undefined
let root: HTMLDivElement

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
  vi.mocked(adminAPI.getOrder).mockResolvedValue({ data: { data: order } } as never)
  vi.mocked(adminAPI.getSettings).mockResolvedValue({ data: { data: { max_refund_days: 30 } } } as never)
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

    expect(adminAPI.getSettings).toHaveBeenCalledWith({ key: 'order_config' })
    expect(document.body.textContent).toContain(t('orderDetail.procurementTitle'))
    expect(document.body.textContent).toContain(t('admin.orders.refundCardTitle'))
  })
})
