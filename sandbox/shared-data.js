// 共享数据的模拟版，数据存在这个浏览器里，同一个浏览器的标签页共用。程序发布网页时把这个文件换成所有访客共用的版本，函数相同。
window.sharedData = (() => {
  const types = ['string', 'number', 'boolean']
  const nameOK = (name) => /^[a-z][a-z0-9_]{0,39}$/.test(name)

  const declared = fetch('/shared-data.json').then((res) => res.json()).then((collections) => {
    for (const [collection, fields] of Object.entries(collections)) {
      for (const [field, type] of Object.entries(fields)) {
        if (!nameOK(collection) || !nameOK(field) || !types.includes(type)) {
          throw new Error(`shared-data.json 里的 ${collection}.${field} 不合规则`)
        }
      }
    }
    return collections
  })

  const check = async (collection, data = {}) => {
    const fields = (await declared)[collection]
    if (!fields) throw new Error(`shared-data.json 里没有声明 ${collection}`)
    for (const [field, value] of Object.entries(data)) {
      if (typeof value !== fields[field]) throw new Error(`${collection}.${field} 没有声明，或者类型不是 ${fields[field]}`)
    }
  }
  const load = (collection) => JSON.parse(localStorage.getItem(`shared-data/${collection}`) ?? '[]')
  const save = (collection, records) => localStorage.setItem(`shared-data/${collection}`, JSON.stringify(records))

  return {
    async list(collection) {
      await check(collection)
      return load(collection)
    },
    async add(collection, data) {
      await check(collection, data)
      const record = { id: crypto.randomUUID(), createdAt: new Date().toISOString(), data }
      save(collection, [record, ...load(collection)])
      return record
    },
    async update(collection, id, data) {
      await check(collection, data)
      if (!load(collection).some((r) => r.id === id)) throw new Error('这条数据已经被删除')
      save(collection, load(collection).map((r) => (r.id === id ? { ...r, data: { ...r.data, ...data } } : r)))
    },
    async remove(collection, id) {
      await check(collection)
      save(collection, load(collection).filter((r) => r.id !== id))
    },
  }
})()
