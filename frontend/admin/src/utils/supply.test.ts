import { describe, expect, it, vi } from 'vitest'
import { changedValues, createProofUploads } from './supply'

describe('changedValues', () => {
  it('只提交改过的字段，清空的选填字段发送空串', () => {
    expect(changedValues({ primary_email: '', full_name: 'Fictional', proxy: '' }, ['proxy'])).toEqual({
      full_name: 'Fictional',
      proxy: '',
    })
  })
})

describe('createProofUploads', () => {
  it('重试时不重复上传同一个文件', async () => {
    let next = 1
    const upload = vi.fn(async () => next++)
    const uploads = createProofUploads(upload)
    const first = new File(['a'], 'a.png')
    const second = new File(['b'], 'b.png')

    await uploads([first])
    expect(await uploads([first, second])).toEqual({ 'a.png': 1, 'b.png': 2 })
    expect(upload).toHaveBeenCalledTimes(2)
  })
})
