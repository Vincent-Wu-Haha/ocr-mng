#!/usr/bin/env bash
# Build the pinned OCR CLI in a disposable directory. Keep upstream untouched.
set -euo pipefail
commit=d924178d2637413fbf924d138922a59a778c2c5a
out=${1:?usage: build-ocr-no-retry.sh OUTPUT [LOCAL_OCR_CHECKOUT]}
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

# Both SDKs consult shouldRetry after the request context check. Stop only
# timeouts and throttling, even when a provider advertises Retry-After.
go mod vendor
for sdk in openai/openai-go/v3 anthropics/anthropic-sdk-go; do
    dir=vendor/github.com/$sdk/internal/requestconfig
    file=$dir/requestconfig.go
    test "$(grep -c 'if !shouldRetry(cfg.Request, res' "$file")" = 1
    sed -i.bak 's/if !shouldRetry(cfg.Request, res/if stopReviewRetry(res, err) || !shouldRetry(cfg.Request, res/' "$file"
    cat > "$dir/review_policy.go" <<'GO'
package requestconfig

import (
    "errors"
    "net"
    "net/http"
)

func stopReviewRetry(res *http.Response, err error) bool {
    var networkError net.Error
    if errors.As(err, &networkError) && networkError.Timeout() {
        return true
    }
    return res != nil && (res.StatusCode == http.StatusRequestTimeout ||
        res.StatusCode == http.StatusGatewayTimeout || res.StatusCode == http.StatusTooManyRequests)
}
GO
done
CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags \
    "-s -w -X main.Version=v1.14.12-no-timeout-retry -X main.GitCommit=${commit:0:7} -X main.BuildDate=$(git -C "$src" show -s --format=%cI "$commit")" \
    -o "$out" ./cmd/opencodereview
