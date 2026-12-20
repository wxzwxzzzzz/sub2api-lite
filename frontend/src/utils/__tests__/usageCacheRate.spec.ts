import { describe, expect, it } from 'vitest'
import { formatUsageCacheRate } from '../usageCacheRate'

describe('usage cache rate', () => {
  it.each([
    [{ input_tokens: 40_000, cache_read_tokens: 278_272, cache_creation_tokens: 1_728 }, '87.0%'],
    [{ input_tokens: 2_000, cache_read_tokens: 1 }, '<0.1%'],
    [{ cache_read_tokens: 100 }, '100%'],
    [{ input_tokens: 50 }, '0%'],
    [{ cache_creation_tokens: 10 }, '0%'],
    [{ input_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0 }, null],
    [{}, null],
    [{ input_tokens: -1, cache_read_tokens: 10 }, null],
    [{ input_tokens: 100, cache_read_tokens: Number.NaN }, null],
    [{ cache_read_tokens: 80, cache_creation_tokens: Infinity }, null],
  ] as const)('formats the prompt buckets %j', (row, expected) => {
    expect(formatUsageCacheRate(row)).toBe(expected)
  })
})
