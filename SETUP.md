# 初期設定とエラー時の対応

ZIP を展開して `dcl-1.1.1` に移動します。macOS / Linux では `./dcl`、Windows では `.\bin\windows-amd64\dcl.exe` などを使います。インストール先は固定していません。普段使う場合は対象の `bin` 内の実行ファイルを PATH から見える場所に配置できます。`./dcl` は配布フォルダ用のランチャーなので、単体で移動する場合は OS 向けのバイナリを選びます。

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
