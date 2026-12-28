window.sharedData = (() => {
  // here.now 保留了 id、status 这些字段名，所以存的时候都加上前缀。
  const encode = (data) => Object.fromEntries(Object.entries(data).map(([field, value]) => [`f_${field}`, value]))
  const decode = ({ id, createdAt, data }) => ({
    id,
    createdAt,
    data: Object.fromEntries(Object.entries(data).map(([field, value]) => [field.slice(2), value])),
  })

  const request = async (method, path, data) => {
    const res = await fetch(`/.herenow/data/${path}`, {
      method,
      headers: data && { 'content-type': 'application/json' },
      body: data && JSON.stringify(encode(data)),
    }).catch(() => {
      throw new Error('网络连接失败，请稍后再试')
    })
    if (res.ok) return res.json()
    if (res.status === 404 && method === 'DELETE') return
    if (res.status === 404 && method === 'PATCH') throw new Error('这条数据已经被删除')
    if (res.status === 429) throw new Error('操作太频繁，请稍后再试')
    throw new Error(`共享数据读写失败（${res.status}）`)
  }

  return {
    async list(collection) {
      const records = []
      let cursor = ''
      do {
        const page = await request('GET', `${collection}?limit=100${cursor && `&cursor=${encodeURIComponent(cursor)}`}`)
        records.push(...page.records.map(decode))
        cursor = page.nextCursor ?? ''
      } while (cursor)
      return records
    },
    async add(collection, data) {
      return decode((await request('POST', collection, data)).record)
    },
    async update(collection, id, data) {
      await request('PATCH', `${collection}/${id}`, data)
    },
    async remove(collection, id) {
      await request('DELETE', `${collection}/${id}`)
    },
  }
})()
