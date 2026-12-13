import { describe, expect, it } from 'vitest'
import { meetsDifficulty, sha256, sha256Hex, solveProof } from '@/utils/pow'

// PoW 的正确性依赖两处与后端严格一致：SHA-256 实现本身、以及
// `${challenge}:${nonce}` 这个拼接规则。前者用标准向量钉住，后者用
// 已知解答交叉验证（后端 authn.CheckProof 用同一规则）。

describe('前端 PoW', () => {
  it('SHA-256 与 FIPS 180-4 标准向量一致', () => {
    expect(sha256Hex('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
    expect(sha256Hex('')).toBe('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855')
    // 跨越分组边界的输入：55/56/64 字节是填充逻辑最容易写错的长度
    expect(sha256Hex('a'.repeat(55))).toBe('9f4390f8d30c2dd92ec9f095b65e2b9ae9b0a925a5258e241c9f1e910f734318')
    expect(sha256Hex('a'.repeat(56))).toBe('b35439a4ac6f0948b6d6f9e3c6af0f5f590ce20f1bde7090ef7970686ec6738a')
    expect(sha256Hex('a'.repeat(64))).toBe('ffe054fe7ae0cb6dc65c3af9b61d5209f439851db43d0ba5997337df154668eb')
  })

  it('求解结果满足难度，且改挑战后同一解答不成立', () => {
    const challenge = 'deadbeefdeadbeefdeadbeefdeadbeef'
    const nonce = solveProof(challenge, 10, 1 << 20)
    expect(nonce).toBeGreaterThanOrEqual(0)

    const enc = new TextEncoder()
    expect(meetsDifficulty(sha256(enc.encode(`${challenge}:${nonce}`)), 10)).toBe(true)
    // 换挑战后同一 nonce 不应再满足（这条与后端校验规则一致才安全）
    expect(meetsDifficulty(sha256(enc.encode(`deadbeefdeadbeefdeadbeefdeadbee0:${nonce}`)), 10)).toBe(false)
  })

  it('找不到解时返回 -1 而不是 0', () => {
    // 极低迭代上限，几乎必然找不到 40 位的解
    expect(solveProof('x', 40, 2)).toBe(-1)
  })
})
