# ビルドと配布物の確認

`go.mod` の最低版は Go 1.26.0 です。CI は Go 1.26 系を使用します。必要な Go モジュールは `vendor/` に収録しています。Go のツールチェーンを用意した環境で、外部モジュールのダウンロードなしにビルドできます。

## 手元の OS 用にビルド

```sh
GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 go build -mod=vendor -buildvcs=false -trimpath -ldflags="-s -w" -o dcl-local .
./dcl-local version
./dcl-local check --offline examples/after.txt
```

PowerShell では次のように指定します。

```powershell
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
$env:CGO_ENABLED = '0'
go build -mod=vendor -buildvcs=false -trimpath -ldflags="-s -w" -o dcl-local.exe .
.\dcl-local.exe version
```

`GOOS` を `darwin`、`linux`、`windows`、`GOARCH` を `arm64`、`amd64` に設定すると各環境向けにビルドできます。一般的な Linux 配布環境を想定しており、動的ローダーやランタイムライブラリを省いた最小イメージは未確認です。

## テスト

```sh
go test -mod=vendor -buildvcs=false ./...
go vet -mod=vendor -buildvcs=false ./...
go test -mod=vendor -buildvcs=false -race ./...
go test -mod=vendor -buildvcs=false -run '^$' -fuzz '^FuzzSegment$' -fuzztime 15s .
```

`-race` には対応環境と cgo 用の C コンパイラが必要です。追加の CLI 試験は Linux x86-64 で同梱実行ファイルを使います。`jsonschema` と `pexpect` を用意してください。`qa/integration.py` は模擬の Ollama と通信するため `127.0.0.1:11434` を一時的に使用します。

```sh
python3 -B qa/offline.py
python3 -B qa/tui.py bin/linux-amd64/dcl
python3 -B qa/integration.py
python3 -B runtimes/test_decide.py
```

最後の Python テストでは、`DCL_TEST_LAYA_DIR` と `DCL_TEST_LAYA_LIB` に信頼できるローカルのモデルフォルダと共有ライブラリの絶対パスを指定したときだけ、実モデルのテストも行います。

## 整合性とライセンス

配布フォルダのルートで、Linux では `sha256sum -c SHA256SUMS`、macOS では `shasum -a 256 -c SHA256SUMS` を実行します。一覧は `SHA256SUMS` 自身を除く全ファイルを対象とします。検査できるのは同梱目録との一致です。外部署名による発行者の証明はありません。

依存モジュールの版は [vendor/modules.txt](vendor/modules.txt)、各ライセンスは対応する `vendor/` 以下の `LICENSE` または `LICENSE.txt`、Go 自体のライセンスは [docs/GO-LICENSE](docs/GO-LICENSE) に収録しました。別途入手するモデル、MLX と LibLayaX には配布元の利用条件が適用されます。

## リリース

macOS または Linux で Git、Go、Python 3、zip、shasum を用意し、変更をコミットした状態で `bash scripts/package.sh` を実行すると、全6環境を含む ZIP と SHA-256 ファイルが `dist/` に生成されます。配布前に `author.go` の cliVersion、README、SETUP、AGENT-USE と qa/integration.py のバージョンを揃えてください。

main の公開対象コミットに `vX.Y.Z` 形式のタグを付けて push すると、3 OS の CI がすべて成功し、タグが cliVersion と一致した場合に GitHub Releases へ公開します。本体は [MIT](LICENSE) です。
