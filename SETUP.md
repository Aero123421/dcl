# 初期設定とエラー時の対応

## スクリプトで導入する

[インストールと削除のコマンド](README.md#コマンドでインストール更新) は、実行時点の最新の正式リリースを使います。macOS / Linux では `curl`、`unzip`、`sha256sum` または `shasum`、Windows では PowerShell 5.1 以降を使います。どちらも x64 / ARM64 に対応しています。

| OS | 既定の配置先 |
| --- | --- |
| macOS / Linux | `$HOME/.local/bin/dcl` |
| Windows | `%LOCALAPPDATA%\Programs\dcl\bin\dcl.exe` |

実行ファイルだけで組み込み検査を利用できます。サンプルやドキュメントを手元に置くには ZIP を展開してください。モデルの追加は [MODEL.md](MODEL.md) を参照してください。

### どこからでも dcl を実行する

インストーラーはシェルの設定を変更しません。コマンドが見つからない場合は、現在のターミナルに以下を適用します。macOS / Linux で毎回使う場合は、利用中のシェルの設定ファイル（例 `~/.zshrc` や `~/.bashrc`）に同じ行を追加します。

```sh
export PATH="$HOME/.local/bin:$PATH"
dcl version
```

Windows で毎回使う場合は「ユーザー環境変数」の Path に `%LOCALAPPDATA%\Programs\dcl\bin` を追加し、ターミナルを開き直します。現在の PowerShell だけなら次の手順です。

```powershell
$env:Path = "$env:LOCALAPPDATA\Programs\dcl\bin;$env:Path"
dcl version
```

### 保存先やバージョンを指定する

スクリプトを保存して中身を確認してから実行することもできます。以下は v1.3.0 を通常と異なる場所に導入する例です。更新・削除時には同じ保存先を指定します。

```sh
curl -fsSL https://raw.githubusercontent.com/Aero123421/dcl/main/install.sh -o install.sh
sh install.sh --version 1.3.0 --dir "$HOME/bin"
"$HOME/bin/dcl" version
```

この配置を解除する場合は `sh install.sh uninstall --dir "$HOME/bin"` を実行します。

```powershell
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/Aero123421/dcl/main/install.ps1 -OutFile install.ps1
.\install.ps1 -Version 1.3.0 -InstallDir "$HOME\bin"
& "$HOME\bin\dcl.exe" version
```

この配置を解除する場合は `.\install.ps1 uninstall -InstallDir "$HOME\bin"` を実行します。保存したスクリプトの実行が制限されている場合は、ZIP を使うこともできます。

### ファイルの確認と削除範囲

- ダウンロードした ZIP を同じリリースの SHA-256 ファイルと照合してから、対象の実行ファイルを取り出します。チェックサムは破損を検出するためのものです。発行者の電子署名は付いていません。
- インストール先の `.dcl-install.sha256` に実行ファイルのハッシュを保存します。管理情報がない既存の同名ファイルや、インストール後に内容が変わった実行ファイルは上書き・削除しません。競合した場合は別の保存先を選べます。
- 削除時にリリースのダウンロードは不要です。保存済みのスクリプトならオフラインで削除できます。設定、モデル、OS に保存した認証情報、手動で追加した PATH、インストール先のディレクトリはそのまま残します。

## ZIP から実行する

ZIP を展開して `dcl-1.3.0` に移動します。macOS / Linux では `./dcl`、Windows では `.\bin\windows-amd64\dcl.exe` などを使います。インストール先は固定していません。普段使う場合は対象の `bin` 内の実行ファイルを PATH から見える場所に配置できます。`./dcl` は配布フォルダ用のランチャーなので、単体で移動する場合は OS 向けのバイナリを選びます。

| 環境 | 実行ファイル |
| --- | --- |
| Apple Silicon | `bin/darwin-arm64/dcl` |
| Intel Mac | `bin/darwin-amd64/dcl` |
| Windows x64 | `bin/windows-amd64/dcl.exe` |
| Windows ARM64 | `bin/windows-arm64/dcl.exe` |
| Linux x86-64 | `bin/linux-amd64/dcl` |
| Linux ARM64 | `bin/linux-arm64/dcl` |

## 検査結果を見てから設定する

```sh
./dcl version
./dcl doctor
./dcl tui --report examples/result.json
```

`examples/result.json` は `examples/before.txt` を組み込みチェックで検査した結果です。行と列、該当スコアを確認し、Enter でルールを開けます。`3` で設定へ移動し、`s` で変更を確認します。[TUI 操作表](TUI.md)

設定を保存したら計画を確認し、選んだ実行方式に合わせて検査します。次は組み込み検査の例です。

```sh
./dcl check --dry-run --policy dcl-policy.json examples/after.txt
./dcl check --offline --policy dcl-policy.json examples/after.txt
```

- `doctor` は OS、プリセット保存先の状態、登録モデル名を表示します。鍵の読み出しや HTTP 通信は行いません。`doctor --local` のみ従来の Ollama の一覧をループバックに問い合わせます。
- `providers` は対応する実装を表示します。契約、利用枠、API の疎通状況は確認しません。
- `model list` で登録済みモデルを、`model inspect NAME --verify` で登録後に実体が変わっていないかを確認します。登録・再導入は [MODEL.md](MODEL.md) にまとめています。

## よくある状態

| 表示 | 確認すること |
| --- | --- |
| 終了コード 1、`revise` | 修正候補があります。`units` で位置とルールを確認します。 |
| `execution_mode`、`provider_permission` | 端末内で実行するなら `--offline`、計画だけなら `--dry-run` を選びます。クラウドに切り替えて再実行する前に、許可と送信範囲を確認します。 |
| `builtin_preset`、`builtin_evidence` | 独自の質問文や根拠資料には決定モデルが必要です。`-p` で指定したプリセットと判定先を確認します。 |
| `budget_exceeded` | `details` に必要な質問数や送信回数が出ます。検査量を絞り、上限は費用を確認してから設定します。 |
| `context_limit`、`payload_limit` | モデルや API の入力上限に達しました。条件を残して原稿を整理し、質問の文脈か利用モデルを見直します。`--max-questions` は本文長の制限を変更しません。 |
| `session_input` | UTF-8 の JSON を1行に1つ渡します。`id` と `text` の2項目が必須です。 |
| `runtime_exit`、`model_timeout` | メモリ、共有ライブラリ、モデルの整合性を確認し、短い合成例で試します。別サービスへは転送されません。 |
| `auth_unavailable` | [認証の設定](AUTH.md) で対象の資格情報と OS の保管庫を確認します。 |
| `provider_response`、`incomplete` | 部分的な結果は通過扱いにできません。応答エラーと根拠不足を区別し、判定条件を確認します。 |
| `policy_mismatch`、`model_mismatch` | 設定やモデルを変更していないか確認します。判定後に期待ハッシュを更新すると条件を固定できません。 |
| ファイルが既にある | TUI で別のファイル名を選びます。ポリシー保存にはハードリンク対応の書き込み可能な場所が必要です。 |
| 端末が狭い、色が合わない | 80桁以上に広げるか、`--light`、`NO_COLOR` を試します。CI やパイプでは `dcl policy` を使用します。 |

判定の前に失敗した場合、エラー JSON の `code` と `phase` を確認します。原稿や認証情報を診断ログにコピーする必要はありません。OS やシェルが起動自体を拒んでいる場合は、配布物の整合性と [ビルド方法](BUILD.md) を確認してください。
