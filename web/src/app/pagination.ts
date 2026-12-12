export async function allPages<T extends { items: unknown[]; total: number }>(fetchPage: (page: number) => Promise<T>): Promise<T> {
  const first = await fetchPage(1);
  const items = [...first.items];
  const size = items.length;
  if (!size && first.total) throw new Error('分页读取不完整，请重试');
  // Bound the fan-out for large inventories and preserve page order even
  // when responses arrive out of order.
  for (let page = 2; items.length < first.total;) {
    const count = Math.min(3, Math.ceil((first.total - items.length) / size));
    const batch = await Promise.all(Array.from({ length: count }, (_, i) => fetchPage(page + i)));
    for (const next of batch) {
      if (!next.items.length) throw new Error('分页读取不完整，请重试');
      items.push(...next.items);
    }
    page += count;
  }
  return { ...first, items } as T;
}
