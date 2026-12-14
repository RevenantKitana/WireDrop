#!/usr/bin/env bash
set -e
cd "$(dirname "$0")/.."

echo "================================================================"
echo "  BUILDING WIREDROP (100% GO STANDARD LIBRARY - MULTI-PLATFORM)"
echo "================================================================"
echo ""

mkdir -p dist

export CGO_ENABLED=0

echo "[*] 1/4 Compiling Linux AMD64 (dist/wiredrop-linux-amd64) ..."
GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o dist/wiredrop-linux-amd64 .

echo "[*] 2/4 Compiling Linux ARM64 (dist/wiredrop-linux-arm64) ..."
GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o dist/wiredrop-linux-arm64 .

echo "[*] 3/4 Compiling Windows AMD64 GUI Zero-Console (dist/wiredrop.exe) ..."
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H=windowsgui" -o dist/wiredrop.exe .

echo "[*] 4/4 Compiling Windows AMD64 CLI (dist/wiredrop-cli.exe) ..."
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o dist/wiredrop-cli.exe .

echo ""
echo "================================================================"
echo "  [OK] ALL BUILDS COMPLETED SUCCESSFULLY!"
echo "================================================================"
ls -lh dist/wiredrop*
