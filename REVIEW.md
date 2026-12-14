# 原稿を検査する

```sh
dcl draft.txt
dcl chapter1 chapter2.md --summary
printf '%s' '言うまでもなくこれは極めて重要な一歩だ' | dcl -
dcl docs/ --watch
dcl diff before.txt after.txt
dcl draft.txt --html > review.html
```

ファイルは行・列、標準入力は先頭からの文字番号で示します。どちらも 1 始まりです。既定では拡張子や句読点にかかわらず本文として検査します。コードや引用を除外したい場合は `--format markdown` を指定します。オプションはファイル名の前後どちらにも書けます。コマンド名と重なるファイルには `./scan`、ハイフンで始まる名前には `dcl -- -draft` を使います。

- 通常表示には原文の一部が入ります。`--summary` で一覧に、`--quiet` で終了コードだけにできます。検査結果は 0 が指摘なし、1 が要確認、2 が未完了またはエラーです。
- `--json` は 1 ファイルならオブジェクト、複数または 0 ファイルなら配列です。`--text` を足すと指摘箇所の原文も含めます。`--html` は原稿全文を含むため、保存先と共有相手に注意してください。
- `diff` は組み込み検査のルール別に修正前、修正後、新規の件数を返します。同じルールと同じ指摘文字列を出現回数分だけ対応付けます。JSON レポート同士は従来の比較です。JSON を原稿として扱う場合は `--drafts` を付けます。
- `scan`、`check`、`gate` などの既存コマンドは従来どおりオプションをパスの前に書きます。自動化で固定のスキーマが必要な場合は `scan --json` を使えます。

## フォルダと Git

直接指定は UTF-8 の任意のファイル名に対応します。一括選択では md、mdx、markdown、txt、rst、adoc と拡張子のない原稿を候補にします。フォルダ走査では隠しディレクトリ、vendor、node_modules、シンボリックリンク、拡張子のない実行ファイルを除外します。上限は 1 件 1 MiB、合計 4,096 件・64 MiB です。

`.gitignore` と `.dclignore` の一般的なパターン（`*.txt`、`tmp/`、`/draft.md`、`!keep.txt` など）を読みます。Git のパターン仕様の一部に対応しています。明示したファイルは除外しません。`--dry-run` で一覧を確認できます。

| コマンド | 検査対象 |
| --- | --- |
| `dcl --staged` | インデックスにある追加・変更行 |
| `dcl --changed` | HEAD と作業ツリーの差分、未追跡の原稿 |
| `dcl --since main` | 指定コミットと作業ツリーの差分 |
| `dcl docs/ --watch` | 約 650 ミリ秒間隔で保存を検知。Ctrl+C で終了 |

Git 指定は追加・変更行と重なる候補を検査し、判定では周辺も読みます。監視はローカル限定です。未変更ファイルを再判定せず、モデル利用時は質問・対象・前後の文脈が一致する範囲の回答を再利用します。挿入によって分割位置が変わると再判定が増えます。組み込み検査は文をまたぐ繰り返しを追うため、変更したファイル全体を検査します。

## 判定基準を作る

```sh
dcl init
dcl --suggest --prompt '前後の段落で数値が矛盾している'
dcl model install laya
dcl --suggest --model laya --prompt '根拠のない称賛'
dcl draft.txt "根拠のない称賛があるか？" --model laya
dcl draft.txt --model laya --prompt '対象部分に根拠のない称賛がありますか？'
dcl draft.txt --model laya --prompt-file dcl-question.txt --resume
```

原稿または `-` の直後に短い判定基準を書けます。実在するファイルは常にファイルとして扱います。空白・ひらがな・疑問符のいずれかを含み、拡張子やパス区切りを含まない未存在の第2引数を質問に変換します。曖昧な場合は質問に `--prompt`、ファイル一覧の前に `--` を付けてください。独自の判定にはモデルが必要です。

`--suggest` 単独の提案は定型処理です。判定モデルを指定すると、判定基準についての 3 問の回答から、読む範囲としきい値の候補を選びます。質問文は入力とテンプレートから作ります。原稿は読みません。採用前に要修正例と問題のない例の両方で確認してください。外部の執筆 AI が複数のルールや評価用の例を設計する手順は `dcl help preset --lang ja` で読めます。

`init` は作業フォルダに `.dcl.json` を新規作成します。提案の `settings` オブジェクトだけをコピーして利用できます。使用可能な項目は `format`、`threshold`、`prompt` または登録名の `preset`、`model`、`window`、`step`、`min-window`、`context`、`refine` です。最も近い親設定をリポジトリのルートまで探します。コマンドラインが優先され、`--no-config` で無視できます。送信許可は保存できません。

`--preset` は各質問としきい値を範囲ごとに適用します。証拠、ルールの動作、単位を含む正式なポリシーの検査には `check` または `gate` を使います。

## 進捗、再開、送信の確認

`--progress` は進捗、経過時間、残り時間の目安を標準エラーに表示します。再判定で総数は増えます。`--input-per-million` と `--output-per-million` に 100 万トークンあたりのドル単価を渡すと、使用量が取れる場合に概算を表示します。

モデル検査を再開するには同じコマンドに `--resume` を付けます。作業フォルダごとに OS のユーザーキャッシュの `dcl/scan` にハッシュとスコアを保存します。通常の新規モデル検査で更新されます。ローカルのファイル検査では再開用の引数も保存し、`dcl --resume` だけで呼び出せます。標準入力、監視、質問の直接指定、質問ファイル、外部サービスの場合は元のコマンドを再指定します。中身が変わり得るモデル名での再利用には注意してください。最終監査の `gate` はこのキャッシュを使いません。

```sh
dcl docs/ --provider openai --max-requests 100 --dry-run
dcl docs/ --provider openai --max-requests 100 --allow-cloud --confirm-files SHA256
```

対話端末での一括検査は `dcl docs/ --provider openai --max-requests 100 --allow-cloud` で、送信先・対象ファイル・リクエスト上限を表示します。`y` で今回の送信だけを許可し、Enter で中止します。CI、パイプ、JSON・HTML・静かな出力では上の2コマンドを使い、一覧を確認してから SHA256 をプレビューの値に置き換えます。パス、内容、モデル、質問などが変わると再確認になります。単一ファイルもクラウドへの送信には `--allow-cloud` が必要です。

## Tab 補完

`dcl completion install zsh` で設定し、新しいシェルを開きます。`dcl completion uninstall zsh` で同じ設定だけを取り除きます。本体を削除する前に実行してください。bash、zsh、fish、powershell が指定できます。シェル名を省略すると環境から選びます。`dcl completion bash` のようにシェル名だけ渡すと、設定を書き換えずスクリプトを出力します。

## English quick start

Run `dcl --lang en` to open the home screen. Press `l` to switch languages or set `DCL_LANG=en` for future sessions. Use the arrow keys and Enter to select a file, paste text or try a sample. Type part of a filename to filter the list. Esc goes back. Open settings directly with `dcl tui --lang en`.

Run `dcl draft.txt` for highlighted findings, `dcl -` for stdin, or `dcl docs/ --watch` to review on save. Built-in checks work offline. See `dcl help review` for output modes and `dcl help scan` for model limits. Install Tab completion with `dcl completion install bash` and restart the shell. Remove it with `dcl completion uninstall bash`.
