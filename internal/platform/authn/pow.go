package authn

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"time"
)

// PoW 是工作量证明挑战：服务端发一个随机串，客户端要找 nonce 使
// sha256(challenge + ":" + nonce) 的前导零位数达到 difficulty。
//
// 为什么用它：图片验证码已经被 OCR 与打码平台打穿，而 PoW 是唯一
// 「用户无感、脚本有成本」的方案——正常人算一次几十毫秒，脚本每尝试
// 一次都要付同样的 CPU，吞吐从上千/秒降到几十/秒。
//
// 它不是密码学边界：客户端可以是 GPU 或预计算。所以只作为「抬高成本」的
// 一层，真正的防线仍然是失败阶梯、锁定与出口限流。
type PoW struct {
	cache  PoWStore
	prefix string
	ttl    time.Duration
}

// PoWStore 是挑战的短期存储，复用缓存实现（Redis 时多实例共享）。
// Delete 用可变参数签名是为了直接接受 cache.Cache，不额外包一层适配。
type PoWStore interface {
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, keys ...string) error
}

// NewPoW 创建挑战组件。
func NewPoW(store PoWStore) *PoW {
	return &PoW{cache: store, prefix: "pow:ch:", ttl: 2 * time.Minute}
}

// Challenge 下发一个挑战，返回挑战串与难度。
//
// 难度由调用方按失败次数决定：平民难度 16 位，失败越多越高。
// 挑战一次性、两分钟过期，防止提前算好复用。
func (p *PoW) Challenge(ctx context.Context, difficulty int) (string, error) {
	if difficulty < 8 {
		difficulty = 8
	}
	if difficulty > 24 {
		// 上限 24：再高会让低端设备算到秒级，正常用户开始有感知
		difficulty = 24
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	ch := hex.EncodeToString(b[:])
	if err := p.cache.Set(ctx, p.prefix+ch, []byte(strconv.Itoa(difficulty)), p.ttl); err != nil {
		return "", err
	}
	return ch, nil
}

// Difficulty 返回该挑战要求的难度；挑战不存在（过期或已用）返回错误。
func (p *PoW) Difficulty(ctx context.Context, challenge string) (int, error) {
	if challenge == "" {
		return 0, errors.New("缺少挑战")
	}
	b, err := p.cache.Get(ctx, p.prefix+challenge)
	if err != nil || len(b) == 0 {
		return 0, errors.New("挑战不存在或已过期")
	}
	n, err := strconv.Atoi(string(b))
	if err != nil {
		return 0, errors.New("挑战数据损坏")
	}
	return n, nil
}

// Verify 校验解答并立即作废挑战。
//
// 必须先取难度再删：挑战是一次性的，重复提交同一个解答不应再次通过——
// 否则一次计算可以被无限次用于撞库。
func (p *PoW) Verify(ctx context.Context, challenge string, nonce int64, difficulty int) bool {
	want, err := p.Difficulty(ctx, challenge)
	if err != nil {
		return false
	}
	// 调用方指定了更高难度时以调用方为准（失败次数在挑战下发后又涨了）
	if difficulty > want {
		want = difficulty
	}
	if !CheckProof(challenge, nonce, want) {
		return false
	}
	_ = p.cache.Delete(ctx, p.prefix+challenge)
	return true
}

// CheckProof 判断解答是否满足难度：sha256(challenge:nonce) 的前导零位数 >= difficulty。
//
// 导出是为了让测试与前端实现对齐同一套规则（换个分隔符就会全错）。
func CheckProof(challenge string, nonce int64, difficulty int) bool {
	sum := sha256.Sum256([]byte(challenge + ":" + strconv.FormatInt(nonce, 10)))
	zeros := 0
	for _, b := range sum {
		if b == 0 {
			zeros += 8
			continue
		}
		zeros += leadingZeroBits(b)
		break
	}
	return zeros >= difficulty
}

// leadingZeroBits 返回单字节的前导零位数。
func leadingZeroBits(b byte) int {
	n := 0
	for i := 7; i >= 0; i-- {
		if b&(1<<uint(i)) != 0 {
			break
		}
		n++
	}
	return n
}

// Solve 是给测试用的客户端实现：暴力搜索满足难度的 nonce。
// 生产环境的解答由浏览器计算，服务端不需要它。
func Solve(challenge string, difficulty int, maxIter int64) (int64, bool) {
	for i := int64(0); i < maxIter; i++ {
		if CheckProof(challenge, i, difficulty) {
			return i, true
		}
	}
	return 0, false
}
