import { useStorage } from '@vueuse/core'
import type { ProcurementProduct } from '@/api/workspace'

export function useMerchantFlags(product: ProcurementProduct) {
  const prefix = 'procurement.' + product
  const favorites = useStorage(prefix + '.favorites', new Set<string>())
  if (product === 'openai-phone-verification') {
    // 旧版已保存过空收藏列表。只补一次默认商家，手动取消后不再添加。
    const seeded = useStorage(prefix + '.favorites.seeded', false)
    if (!seeded.value) {
      favorites.value.add('ldxp-2xz9m71j') // 云智仓AI
      seeded.value = true
    }
  }
  // 仅在首次使用时添加默认值，保留用户主动清空的列表。
  const blocked = useStorage(prefix + '.blocked', new Set([
    '16688-s654941', // 传统ai
    '16688-s902803', // 坤坤AI
    '16688-s402946', // 凌创-ai
    'ldxp-av20r3ge' // bend AI
  ]))
  return { favorites, blocked }
}
