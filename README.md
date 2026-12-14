# dcl 1.4.0

日本語・英語の原稿から、見直したい箇所とその位置を返す Go 製の文章リンターです。人は設定を選び、執筆用の AI は JSON を読んで原稿を直し、同じ条件で再検査できます。dcl 自体は原稿を書き換えたり提出したりしません。

[![CI](https://github.com/Aero123421/dcl/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Aero123421/dcl/actions/workflows/ci.yml) · [MIT License](LICENSE) · [リリース一覧](https://github.com/Aero123421/dcl/releases)

## コマンドでインストール・更新

**macOS / Linux**（`curl`、`unzip`、`sha256sum` または `shasum` が必要）

```sh
curl -fsSL https://raw.githubusercontent.com/Aero123421/dcl/main/install.sh | sh
"$HOME/.local/bin/dcl" version
```

**Windows PowerShell**

```powershell
& ([scriptblock]::Create((Invoke-RestMethod https://raw.githubusercontent.com/Aero123421/dcl/main/install.ps1)))
& "$env:LOCALAPPDATA\Programs\dcl\bin\dcl.exe" version
```

同じコマンドを再実行すると最新版に更新できます。管理者権限は不要です。OS と CPU に合わせて GitHub Releases から実行ファイルを取り出し、ユーザー専用の場所に配置します。PATH は変更しません。実行前に [シェル版](install.sh) または [PowerShell 版](install.ps1) の内容を確認できます。

### アンインストール

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/Aero123421/dcl/main/install.sh | sh -s -- uninstall
```

Windows PowerShell

```powershell
& ([scriptblock]::Create((Invoke-RestMethod https://raw.githubusercontent.com/Aero123421/dcl/main/install.ps1))) uninstall
```

スクリプトで配置した本体と管理情報だけを削除します。設定、モデル、認証情報は残ります。[PATH 設定、バージョン指定、保存先の変更](SETUP.md)

## すぐ使う

```sh
dcl                            # ホーム画面。l キーで日本語と英語を切り替え
dcl tui --keys                 # API キーの登録・確認・削除
dcl draft.txt                  # 気になる部分を前後の文章と一緒に表示
dcl draft.txt --watch          # 保存後に再検査
dcl docs/ --summary            # フォルダ全体を一覧
dcl --staged                   # Git にステージした変更を検査
dcl diff before.txt after.txt  # 修正前後を比較
dcl completion install         # Tab 補完を設定。次のシェルから有効
```

英語で始めるには `dcl --lang en`、設定を直接開くには `dcl tui --lang en` を使います。毎回英語にするには `DCL_LANG=en` を環境変数に設定します。

[原稿の検査・判定基準の提案・補完の使い方](REVIEW.md) · [English quick start](REVIEW.md#english-quick-start) · `dcl help review`

## ZIP で試す

**[dcl-1.4.0.zip をダウンロード](https://github.com/Aero123421/dcl/releases/download/v1.4.0/dcl-1.4.0.zip)** （3 OS 共通、x64 / ARM64）。GitHub の Source code や git clone から利用する場合は[ビルド手順](BUILD.md)を参照してください。

ZIP を展開し、`dcl-1.4.0` フォルダで実行します。初回の試用には API キー、追加のモデル、Go、Python、サーバーは不要です。

**macOS と Linux** では同梱のランチャーが CPU を判別します。

```sh
./dcl tui
./dcl check --offline --text examples/before.txt
./dcl check --offline --text examples/after.txt
```

**Windows** では PowerShell から次のように実行します。ARM 版の Windows では `windows-amd64` を `windows-arm64` に置き換えます。

```powershell
.\bin\windows-amd64\dcl.exe tui
.\bin\windows-amd64\dcl.exe check --offline --text examples\before.txt
```

TUI は `q` で終了できます。上の検査は両方とも初期値を使います。設定を保存した場合は `./dcl check --offline --policy dcl-policy.json examples/before.txt` のようにファイルを指定します。以下と各ガイドの `dcl` は、お使いの環境の実行コマンドに読み替えてください。

**API キーの登録** はホームか設定画面で `a` を押し、サービスを選んでキーを貼り付け、Enter で保存します。保管先は [OS の保管庫](AUTH.md) です。

項目をクリックするか、上下で項目を選び、左右で変更します。`1` でルール、`2` で指定した結果、`3` で設定を表示します。`u` で取り消し、`s` で変更を確認して保存します。保存先は毎回新規ファイルです。クラウドを選んでも設定の保存だけでは原稿を送信しません。[キー操作とログの開き方](TUI.md)

## 区切りのない文章から気になる箇所を探す

```sh
./dcl scan --text examples/scan.txt
printf '%s' '待ち時間は十秒から八秒に減った言うまでもなくこれは極めて重要な一歩だ翌日も八秒だった' | ./dcl scan --text
```

ファイルは行・列、標準入力は先頭からの文字番号で示します。上の例では同じ語句を次のように表示します。

```text
examples/scan.txt:2:16–2:34  praise  強調の根拠や具体的な変化が伝わるか確認してください
  "言うまでもなくこれは極めて重要な一歩だ"
```

```text
stdin 16–34文字目  praise  強調の根拠や具体的な変化が伝わるか確認してください
  "言うまでもなくこれは極めて重要な一歩だ"
```

`scan` は拡張子を見ずに全文を調べます。見出しやコードなどを除きたいときは `--format markdown` を追加します。本文の抜粋は `--text` を指定した場合だけ表示します。`--json` では行・列、文字番号、UTF-8 のバイト範囲をすべて取得できます。

標準のオフライン検査は定型の強調・前置き・連続する反復を探します。決定モデルを選ぶと、少しずつずらした範囲に質問し、該当しそうな部分をさらに細かく検査します。独自の質問や予算の指定は [scan ガイド](SCAN.md) を参照してください。候補があると終了コードは 1 です。

## 指摘位置とスコア

同梱の [before.txt](examples/before.txt) を組み込み検査にかけると、5文中3文に指摘が出ます。`after.txt` は指摘なしです。

| 行・列 | 検査項目 | 一致箇所 | スコア |
| --- | --- | --- | ---: |
| 3行32列 | 検証範囲を広げた表現 | `every environment` | 95% |
| 4行1列 | 冗長な前置き | `It is worth noting that` | 95% |
| 5行1列 | 同じ観察結果の繰り返し | `The test passed three times.` | 86% |

- `score_kind=heuristic` は組み込み規則に割り当てた点数です。`p_yes` は決定モデルが質問に「はい」と答える確率です。どちらからも、誰が文章を書いたかは分かりません。`fixture` はデモ用の固定値です。
- `units[].results[].percent` が各項目の点数で、`by_rule.<id>.flagged_percent` がしきい値以上の単位の割合です。後者は上記の各項目で20%です。
- `units[]` が文などの対象範囲、`results[].match` が組み込み規則に一致した語句です。決定モデルは質問ごとに値を返し、語句を自動抽出しません。範囲を絞るには `--unit clause` や `--bytes 107:124` を使えます。[位置と分割の仕様](SEGMENTS.md)
- 既定では本文の抜粋を出力しません。`--text` で抜粋を表示し、`--all` でしきい値未満や記録用の項目も取得できます。JSON に原稿のハッシュや設定したヒントが残る点に注意してください。

## 判定方法を選ぶ

| 用途 | コマンド例 | 必要なもの |
| --- | --- | --- |
| すぐ試す | `dcl check --offline draft.md` | 標準の `security-report` または `-p plain-language` |
| 任意の質問を端末内で判定 | `dcl check --offline --model laya -p review.json draft.md` | 登録済みのモデル |
| クラウドの送信量を確認 | `dcl check --dry-run --provider jev -p review.json draft.md` | 鍵も外部通信も不要 |
| 送信を許可して判定 | `dcl check --provider jev --allow-cloud -p review.json draft.md` | 利用可能な API キーと送信許可 |

ローカルの決定モデルを試す場合は `dcl model install laya` で CPU 版を追加できます。約700 MB のダウンロードが必要です。重みは ZIP に含まれません。Go の子プロセスでライブラリを読み込みます。Apple Silicon の MLX 用アダプターもあります。[モデルの導入](MODEL.md)

**モデルは用途ごとに評価してください。** Laya 多言語版で標準の `security-report` をそのまま使った場合、日英の要指摘例18件のうち16件を見逃しました。組み込みの検査例はルール作成にも使用しています。いずれの成績も実原稿の精度を保証しません。[検証結果](QA.md)

クラウドは OpenAI、Google、Jev に対応する接続処理を用意しています。外部に送る内容には周辺の文脈も含まれます。`--evidence` の送信には、さらに `--allow-cloud-evidence` が必要です。判定先の変更や再送を自動で行いません。API キーは [OS の保管庫](AUTH.md) で管理します。Ollama は従来の設定向けに `--provider ollama --local` で利用できます。[接続先と制限](PROVIDERS.md)

## 執筆用 AI から使う

[エージェント向け手順](AGENT-USE.md) と調査メモを執筆用 AI に渡してください。[架空の調査メモ](examples/reviewer-notes.md) と [対応する JSON](examples/reviewer-feedback.json) も同梱しています。

```sh
dcl help preset --lang ja
dcl help preset --json
dcl preset validate examples/reviewer-feedback.json
dcl check --provider jev --dry-run -p examples/reviewer-feedback.json examples/reviewer-draft.txt
dcl preset ensure examples/reviewer-feedback.json
```

最後のコマンドはプリセットをユーザー設定に登録します。同じ名前で中身が異なると停止します。`--dry-run` は計画だけを出します。実行前に [対照例での評価](EVAL.md) を推奨します。

1. `dcl policy` または TUI で検査条件を保存し、`dcl policy hash FILE` で得た値を呼び出し側で固定します。
2. `check` で指摘位置を取得します。改稿を重ねるときは [連続検査](AGENT-USE.md) と [差分・費用集計](DIFF.md) を利用できます。
3. 最後は `gate` で原稿全体を再検査します。部分的な検査、過去の値の再利用、実行時の設定変更は受け付けません。

検査時の終了コードは `0` が通過または計画完了、`1` が要修正、`2` が判定未完了または実行エラーです。必ず JSON の `status` も確認してください。エラーは原則として標準エラーに JSON で出力します。判定未完了の報告は標準出力に出ます。

## 長い原稿とテキストファイル

```sh
./dcl check --offline --format txt --text draft.txt
./dcl check --offline --text draft.md
./dcl check --offline --unit line --format txt - < notes.txt
```

同じ本文はファイル名にかかわらず同じように扱います。`check` は既定で本文の Markdown 記法を認識します。記号も含めて調べる場合は `--format txt`、メモを行単位で扱う場合はさらに `--unit line` を指定します。TXT 用のポリシーは `./dcl policy --format txt > text-policy.json` で作れます。

原稿は UTF-8 で最大 1 MiB、`check` の分割は種類ごとに最大 16,384 件です。組み込み検査の CLI 既定値は 65,536 問です。モデル判定の既定値は 192 問・4 HTTP リクエストで、最大 65,536 問・4,096 リクエストまで指定できます。保存済みの上限はそのまま適用します。

500 文に 3 ルールを適用すると 1,500 問です。短い文脈を使うプリセットで、送信せずに必要な件数を確認できます。

```sh
./dcl check --dry-run --provider jev -p examples/local-review.json --max-questions 1500 --max-requests 1000 draft.txt
```

長文では `context` に `self`、`previous`、短い `paragraph` を選びます。全文参照が必要な場合はモデルの入力枠に収まるか確認してください。判定バッチは組み立て時に 60,000 バイト、変換後に 65,536 バイト、合計で 64 MiB までです。段落の参照量も延べ 64 MiB までです。超過時は送信前に停止し、文脈を自動で切り詰めません。

## 配布物

- `bin/` に macOS・Linux・Windows の arm64 / amd64 用実行ファイルがあります。macOS での開発者署名・公証や Windows コード署名は行っていません。実行が制限される場合は [ソースからのビルド](BUILD.md) を利用できます。
- [初期設定とエラーへの対処](SETUP.md) / [組み込みルール](BUILTIN.md) / [評価記録](QA.md) / [プリセット作成ガイド](docs/dcl-preset-ja.md)
- `docs/` に JSON Schema と画面例、`examples/` にサンプル、`vendor/` に Go 依存ソースと各ライセンスを収録しています。`SHA256SUMS` で展開後の破損を確認できます。
