#!/usr/bin/env bash
# Build the pinned OCR CLI in a disposable directory. Keep upstream untouched.
set -euo pipefail
commit=d924178d2637413fbf924d138922a59a778c2c5a
out=${1:?usage: build-ocr.sh OUTPUT [LOCAL_OCR_CHECKOUT]}
[[ "$out" = /* ]] || out="$PWD/$out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
src=${2:-}
if [[ -z "$src" ]]; then
    src=$tmp/upstream
    git clone --quiet --depth 1 --branch v1.14.12 https://github.com/alibaba/open-code-review.git "$src"
fi
mkdir "$tmp/build"
git -C "$src" archive "$commit" | tar -x -C "$tmp/build"
cd "$tmp/build"

# Both SDKs consult shouldRetry after the request context check. Keep their
# backoff and body replay logic, and restrict which attempts can reach it.
go mod vendor
for sdk in openai/openai-go/v3 anthropics/anthropic-sdk-go; do
    dir=vendor/github.com/$sdk/internal/requestconfig
    file=$dir/requestconfig.go
    test "$(grep -c 'if !shouldRetry(cfg.Request, res' "$file")" = 1
    sed -i.bak 's/if !shouldRetry(cfg.Request, res/if stopReviewRetry(res, err, retryCount) || !shouldRetry(cfg.Request, res/' "$file"
    cat > "$dir/review_policy.go" <<'GO'
package requestconfig

import (
    "errors"
    "net"
    "net/http"
    "strings"
)

func stopReviewRetry(res *http.Response, err error, retryCount int) bool {
    if res != nil {
        switch res.StatusCode {
        case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
            http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusGatewayTimeout:
            return true
        }
    }
    var timeout net.Error
    if !errors.As(err, &timeout) || !timeout.Timeout() {
        return false
    }
    // Only retry timeouts before sending the model request. A response
    // timeout could mean the provider has already processed the prompt.
    if res != nil || retryCount >= 2 {
        return true
    }
    var op *net.OpError
    if errors.As(err, &op) {
        switch op.Op {
        case "dial", "proxyconnect", "socks connect":
            return false
        }
    }
    // Go's TLS handshake timeout type is private and wrapped by net/http.
    return !strings.HasSuffix(err.Error(), "net/http: TLS handshake timeout")
}
GO
done
CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags \
    "-s -w -X main.Version=v1.14.12-connect-retry -X main.GitCommit=${commit:0:7} -X main.BuildDate=$(git -C "$src" show -s --format=%cI "$commit")" \
    -o "$out" ./cmd/opencodereview
