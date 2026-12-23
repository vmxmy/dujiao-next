import test from 'node:test'
import assert from 'node:assert/strict'
import { loginPathFor } from '../src/utils/loginPath.ts'
import { canRequestDelist, changedValues, createProofUploads, supplierStatusKey } from '../src/utils/supplierConsole.ts'

test('expired supplier sessions return to the supplier login entrance', () => {
  assert.equal(loginPathFor('/supplier/items/3'), '/supplier/login')
  assert.equal(loginPathFor('/supplier'), '/supplier/login')
  assert.equal(loginPathFor('/suppliers-guide'), '/auth/login')
  assert.equal(loginPathFor('/me/orders'), '/auth/login')
})

test('editing sends only touched fields and explicit clears', () => {
  assert.deepEqual(changedValues({ primary_email: '', full_name: 'Fictional' }, ['proxy']), { full_name: 'Fictional', proxy: '' })
})

test('retrying a submission does not upload the same proof twice', async () => {
  let uploads = 0
  const upload = createProofUploads(async () => ++uploads)
  const first = new File(['a'], 'a.png')
  await upload([first])
  assert.deepEqual(await upload([first, new File(['b'], 'b.png')]), { 'a.png': 1, 'b.png': 2 })
  assert.equal(uploads, 2)
})

test('approved accounts show their sale status and stop accepting delist requests once sold', () => {
  const sold = { status: 'approved', sale_status: 'sold', delist_requested_at: null } as const
  assert.equal(supplierStatusKey(sold), 'supplierConsole.saleStatuses.sold')
  assert.equal(canRequestDelist(sold), false)
  assert.equal(canRequestDelist({ ...sold, sale_status: 'reserved' }), true)
  assert.equal(supplierStatusKey({ status: 'pending', sale_status: '' }), 'supplierConsole.statuses.pending')
})
