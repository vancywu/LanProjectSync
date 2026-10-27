package engine

import (
	"crypto/hmac"
	"encoding/hex"
	"net/http"
	"strconv"
)

// 认证头的唯一来源。
//
// 请求侧签名、响应侧签名与校验原先各写一份字面量，同样的 "X-Nonce" 散在 16 处，
// 改协议时必须逐个 grep 对齐。这里把名字、拼接顺序、比对方式和“头还是尾部”的差异
// 收成一处，各个 handler 只表达自己的业务摘要。
const (
	headerTime        = "X-Time"
	headerNonce       = "X-Nonce"
	headerDigest      = "X-Digest"
	headerGrant       = "X-Grant"
	headerAuth        = "X-Auth"
	headerProof       = "X-Proof"
	headerEncoding    = "Content-Encoding"
	headerTrailer     = "Trailer"
	headerAuthLockout = "X-Auth-Lockout"
)

// proofSkewSeconds 是请求时间戳允许的偏移量。
const proofSkewSeconds = 120

// signedRequest 是一次请求的全部签名输入，字段顺序与 requestMAC 的参数一致。
type signedRequest struct {
	method    string
	uri       string
	timestamp string
	nonce     string
	digest    string
	grant     string
	encoding  string
}

// proof 计算请求头 X-Auth 的值。
func (in signedRequest) proof(key []byte) string {
	return requestMAC(key, in.method, in.uri, in.timestamp, in.nonce, in.digest, in.grant, in.encoding)
}

// responseProof 计算响应头 X-Proof 的值：nonce|状态码|正文摘要|证书指纹。
func responseProof(key []byte, nonce string, status int, digest, fingerprint string) string {
	return MAC(key, nonce+"|"+strconv.Itoa(status)+"|"+digest+"|"+fingerprint)
}

// writeProof 把 X-Proof 写进响应头，摘要由调用方按各自的正文口径给出。
func writeProof(w http.ResponseWriter, r *http.Request, key []byte, status int, digest, fingerprint string) {
	w.Header().Set(headerProof, responseProof(key, r.Header.Get(headerNonce), status, digest, fingerprint))
}

// writeProofTrailer 是流式响应的收尾：先声明 Trailer，再在正文写完后补值。
// 头必须在前、值必须在后，两者顺序错了 net/http 会直接丢掉。
func declareProofTrailer(w http.ResponseWriter) {
	w.Header().Set(headerTrailer, headerProof)
}

func writeProofTrailer(w http.ResponseWriter, r *http.Request, key []byte, status int, digest, fingerprint string) {
	w.Header().Set(headerProof, responseProof(key, r.Header.Get(headerNonce), status, digest, fingerprint))
}

// proofHeader 取响应头里的 X-Proof（v3 对端）。
func proofHeader(res *http.Response) string {
	return res.Header.Get(headerProof)
}

// proofTrailer 取流式响应尾部字段里的 X-Proof（v2 对端，以及 quick 流式下载）。
func proofTrailer(res *http.Response) string {
	if res.Trailer == nil {
		return ""
	}
	return res.Trailer.Get(headerProof)
}

// proofFromResponse 取响应里的 X-Proof。
// v3 对端把证明放在头部（可以带精确 Content-Length），v2 对端只能放在尾部字段，
// 所以两处都要看：头里有就用头，否则回退到尾部。
func proofFromResponse(res *http.Response) string {
	if value := proofHeader(res); value != "" {
		return value
	}
	return proofTrailer(res)
}

// sameProof 用常数时间比较两个十六进制证明。
func sameProof(expected, actual string) bool {
	return hmac.Equal([]byte(expected), []byte(actual))
}

// pairingHint 判断一个未签名的 403 是不是“需要重新配对”的提示。
// 只有 64 位十六进制才算提示，其余未签名拒绝一律按校验失败处理：
// 不能让对端仅凭一个状态码就把客户端带回配对流程。
func pairingHint(res *http.Response) bool {
	if res.StatusCode != http.StatusForbidden {
		return false
	}
	header := res.Header.Get(headerProof)
	if len(header) != 64 {
		return false
	}
	_, err := hex.DecodeString(header)
	return err == nil
}
