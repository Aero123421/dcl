# ローカルモデルを登録する

追加ファイルなしで試すには `dcl check --offline examples/before.txt` を使います。既定の `builtin` は組み込みルールの強さを表示する簡易検査です。モデルの肯定確率を使う場合や、独自の質問文を判定する場合は、手元のモデルを次の手順で登録します。

登録するのはモデルの場所と検査用のハッシュです。重み、LibLayaX、Python、MLX-VLM は同梱していません。モデルの配布条件と利用するライブラリの対応環境を確認してください。

## Laya を 1 コマンドで導入する

```sh
dcl model install laya
dcl model inspect laya --verify
dcl check --offline --profile laya --all examples/before.txt
```

**最初のコマンドだけがダウンロードを行います。** [LibLayaX の CPU ライブラリ 1.0.15](https://github.com/DaragonTech/LibLayaX/releases/tag/v1.0.15) と [Laya 多言語版の固定リビジョン](https://huggingface.co/convaiinnovations/laya/tree/ed6524f5ce8961e6b8dbd25004fa9b8ac8e80ec5/multilingual) を取得します。通信量は約 700 MB です。1 GB 以上の空き容量を確保してください。Python は不要です。

- 対応する配布物は macOS、Windows、Linux の各 amd64 と arm64 です。x86-64 版は SSE4.2 に対応した CPU が必要です。OS や glibc の要件は [配布元の対応表](https://github.com/DaragonTech/LibLayaX/blob/v1.0.15/docs/platforms.md) で確認してください。
- 取得先は GitHub、Hugging Face とその指定配信ホストに限定します。インストーラーは環境変数 `HTTPS_PROXY` と `NO_PROXY` を参照します。認証済みの判定 API には接続せず、原稿や API キーも渡しません。インストール中に表示される進捗を省略するには末尾に `--json` を付けます。
- 各ファイルのサイズと SHA-256 を照合し、配布 ZIP から CPU ライブラリだけを取り出します。すべて揃ってから登録し、終了までに最大 20 分待ちます。失敗時は今回作ったフォルダを片付けます。強制終了などでファイルが残る場合があります。
- オフラインの環境では別途入手した重みとライブラリを次節の `model add` で登録してください。

### 保存場所と再登録

| OS | 標準の保存場所 |
| --- | --- |
| macOS | `~/Library/Application Support/dcl/models/laya-cpu-1.0.15` |
| Windows | `%APPDATA%\dcl\models\laya-cpu-1.0.15` |
| Linux | `$XDG_CONFIG_HOME/dcl/models/laya-cpu-1.0.15`。未指定なら `~/.config/dcl/models/laya-cpu-1.0.15` |

同名の登録がすでにあれば `model_exists`、保存先だけが残っていれば `model_assets_exist` で停止します。どちらも既存のファイルを上書きしません。

1. `dcl model inspect laya --verify` が成功する場合はそのまま使えます。
2. 登録を解除しただけで元のファイルを信頼できる場合は、保存先に移動し、次節の登録例で名前を `laya`、モデルのパスを `./multilingual`、ライブラリのパスを `./liblaya.so`、`./liblaya.dylib` または `.\laya.dll` として登録できます。
3. 不完全な場合は実行中のインストールがないことを確認し、該当する保存フォルダを別の場所へ移動してから再試行します。古い登録名も残っている場合のみ、対象を確認して `dcl model remove laya --yes` で登録を解除します。

## 手元の LibLayaX を使う

[Laya](https://huggingface.co/convaiinnovations/laya) の多言語モデルを専用のフォルダに置きます。英語版と多言語版の両方が入っている場合は、多言語版の `multilingual` を指定してください。[LibLayaX](https://github.com/DaragonTech/LibLayaX) は対応する CPU 用の共有ライブラリを別の場所に置きます。次の例ではモデルの登録名を `desk` としています。

```sh
dcl model add desk --runtime liblayax --path ./models/laya/multilingual --library ./lib/liblaya.so
dcl model inspect desk --verify
dcl check --offline --profile desk --all examples/before.txt
```

`--library` は実際のファイル名に置き換えてください。macOS の場合は `.dylib`、Windows の場合は `.dll` を指定します。Go の子プロセスが共有ライブラリを直接読み込みます。サーバーも Python も不要です。Python 経由で呼ぶ場合だけ `--python` を追加してください。

モデルフォルダ直下から次のファイルが見えることを確認します。

- `model.safetensors`
- `rl_agent_config.json`
- `encoder/config.json`
- `tokenizer/tokenizer.json`
- `tokenizer/tokenizer_config.json`

入力上限を超える場合は、プリセット内で各質問の文脈を見直してください。全文が必要な質問では、長文に対応するモデルを使ってください。

## Apple Silicon で MLX を使う

[Liquid AI d1-2B MLX](https://huggingface.co/LiquidAI/d1-2B-MLX-fp16) の重みと設定ファイルを専用のフォルダに配置します。MLX-VLM はモデルフォルダの外で仮想環境に導入します。詳細は [ランタイムの準備](runtimes/README.md) を参照してください。

```sh
dcl model add air --runtime mlx --path ./models/d1-2b --python .venv/bin/python3
dcl check --offline --profile air --dry-run examples/before.txt
dcl check --offline --profile air examples/before.txt
```

`--python` の省略時は登録時に `python3` を探します。仮想環境を使う場合は、そこにある Python 実行ファイルの指定を推奨します。最低限、フォルダ直下に `config.json`、`tokenizer.json`、`calibration.json`、`processor_config.json`、拡張子が `.safetensors` の重みが必要です。追加の設定ファイルや分割された重みも揃えてください。

## 一覧・検証・登録解除

```sh
dcl model list
dcl model inspect desk
dcl model inspect desk --verify
dcl model remove desk --yes
```

- 一覧と通常の `inspect` は登録情報のみを読みます。TUI のモデル選択には正常な登録だけが表示されます。
- `inspect --verify` はファイルを読み直し、登録時のハッシュと照合します。モデルの起動と推論は行いません。初回の実行には公開しても差し支えない短い例文を使ってください。
- 登録名は英小文字で始まる 40 文字以内の英小文字・数字・ハイフン・下線です。Windows の予約名と `builtin` は使えません。同じ名前には上書きできません。
- `remove NAME --yes` は登録だけを削除します。モデル、仮想環境、ライブラリは元の場所に残ります。登録を削除すると、その名前を参照するポリシーは利用できなくなります。
- 更新時は新しい名前で登録し、ポリシーも作り直します。登録名や絶対パスが変わると、同じ内容でもハッシュは変わります。

## 何を確認するか

モデルを読み込む前に、登録名、ランタイム、パス、モデルフォルダのファイル、指定した Python 実行ファイルまたは共有ライブラリの SHA-256 を照合します。モデルの容量によっては数秒以上かかります。フォルダに別のファイルを追加すると、内容が変わったと判定されます。

登録時の検査は配布元の証明やコードの安全性の保証にはなりません。共有ライブラリ、その依存先、Python 環境には、公開元と整合性を確認したものだけを使ってください。Python の追加パッケージや共有ライブラリが間接的に読み込む別のライブラリは、照合対象に含みません。モデル、ランタイム、設定フォルダは、他の利用者が変更できない場所に置き、実行中のファイル変更を避けてください。

| エラー | 確認すること |
| --- | --- |
| `model_download`、`model_cancelled` | 通信制限、タイムアウト、プロキシの設定を確認します。ネットワークなしで使う場合は `model add` を利用します。 |
| `model_integrity`、`model_archive` | 取得内容が固定した配布物と一致しません。異なるファイルを同名で登録せず、配布元と dcl の版を確認してください。 |
| `model_storage` | 保存先の書き込み権限と空き容量を確認します。 |
| `model_missing` | 登録名と実行ユーザーが正しいか、`dcl model list` で確認します。 |
| `model_path` | 読み取れるフォルダとファイルを指定します。Python は実行権限のある `python3` などを指定します。 |
| `model_files` | 専用フォルダに必要なデータだけを置きます。シンボリックリンク、実行コード、pickle、仮想環境を混在させないでください。上限は登録全体で 32 GiB、モデルフォルダは 4,096 項目、深さ 12 です。 |
| `model_record`、`model_changed` | 登録情報またはファイルの内容を確認します。変更元を確認できるまで、再登録を控えてください。 |
| `model_registry` | OS のユーザー設定フォルダ以下の `dcl/models` とアクセス権を確認します。Unix では専用フォルダを 0700、各登録ファイルを 0600 で作成します。登録先にはハードリンクを作成できるファイルシステムが必要です。 |

モデルの実行中にエラーが発生しても、別のモデルやクラウドに自動で送信し直すことはありません。
