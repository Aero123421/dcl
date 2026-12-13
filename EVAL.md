# 判定ルールとモデルを評価する

`dcl eval` はラベル付きの例で一つのモデルを評価します。`dcl benchmark` は複数のモデルに同じ例を順番に渡し、同じ基準で集計します。原稿を直す AI が新しいルールを導入する前に、拾うべき表現と残すべき表現を区別できるか検証する用途を想定しています。

## まず通信せずに見積もる

```sh
dcl eval -p security-report --dry-run
dcl benchmark --providers local,google,openai,jev --dry-run
dcl eval -p plain-language --cases examples/eval-plain.json --dry-run
```

`security-report` の [組み込み例](examples/eval-pairs.json) は日本語9組と英語9組で、`scope`、`filler`、`repeat` が各6組です。1モデル1巡で36原稿を調べ、36か所に付けたラベルで採点します。前後の文と他ルールの判定も行うため、1巡の判定は180問です。ローカルの直接実行は HTTP 0件、各クラウドは36件です。上の4モデルの合計は720問、108リクエストです。実際の契約料金は利用するサービスで確認してください。

`--dry-run` は API キーやモデルの重みを使いません。登録済みモデルの識別情報と、プリセットの互換性を確認します。引数なしでは `local:builtin` の計画を返します。`status` は `planned` となり、品質の数値は出ません。`questions`、`requests`、`body_bytes` は全モデルと全反復の合計です。`body_bytes` は送信予定の JSON 本文のバイト数です。直接実行で推論プロセスに渡すバッチ数は `local_batches` に分けて記録します。0件のときは省略します。各モデルの内訳は `results` にあります。

## 実測する

```sh
dcl eval --offline --repeat 2 --all
dcl eval -p plain-language --cases examples/eval-plain.json --offline
dcl benchmark --local --providers ollama:nimble,ollama:clef --min-f1 0.8 --min-pair 0.7
```

`--offline` は `local` 専用です。Ollama を含む HTTP 接続を行うプロバイダーは選択できません。`--dry-run --offline` はローカル実行の計画だけを表示します。`--local` だけでも組み込みのルールを実行します。従来の Ollama を利用する場合は `--provider ollama --local` と指定してください。

`builtin` は組み込み2種類のプリセットを固定ルールで評価します。独自の質問文を含むプリセットには決定モデルを選びます。例えば [端末にモデルを登録](MODEL.md)して `desk` と命名した場合、次のように評価できます。

```sh
dcl eval --offline --profile desk -p examples/report-review.json --cases examples/eval-review.json
dcl benchmark --offline --providers local:builtin,local:desk --repeat 2
```

`eval` では `--provider NAME --model MODEL`、`benchmark` では `--providers NAME[:MODEL],NAME[:MODEL]` を使えます。比較対象は8件までです。プロバイダーを指定する場合は `--offline`、`--dry-run`、`--local`、`--allow-cloud` のいずれかを選びます。

クラウドを含む実測には明示したプロバイダーと `--allow-cloud` が必要です。次の実測コマンドは設定済みのサービスにルールとテスト原稿を送信し、利用料が発生することがあります。公開できる架空の例を使ってください。途中で失敗した場合にも送信済みのリクエストは取り消せません。

```sh
dcl eval --provider openai --allow-cloud
dcl benchmark --providers ollama,google,openai,jev --allow-cloud
```

- `--repeat` は1〜10回です。毎回判定し直します。登録したローカルモデルは対象モデルごとに同じ推論プロセスを再利用します。`--max-questions` の既定値は1024問、`--max-requests` は256リクエストです。上限は全モデルと全反復に適用します。各原稿にも1024問、32リクエストの上限があります。全件を計画してから送信します。モデル間で予算を使い回す処理はありません。
- `--min-f1` と `--min-pair` は0〜1です。既定値は両方とも0です。比較する全モデルが各基準以上なら `completed`、一つでも届かなければ `below_threshold` になります。前者の終了コードは0、後者は1です。`planned` も終了コード0のため、自動化では必ず `status` を確認します。
- 設定エラー、予算超過、30分のタイムアウト、結果欠落、プロバイダー失敗などでは終了コード2を返します。途中までの評価を集計結果として出すことや、別モデルへの自動切り替えは行いません。
- `--all` を付けると `results[].targets` に各ラベルの判定値、期待値、対象の `unit_id` と位置が入ります。`start_byte` と `end_byte` は各原稿内の0始まり、終端を含まない UTF-8 バイト範囲です。原稿本文は出力しません。ID は出力に現れるため、機密情報を含めないでください。

## ラベル付きの例を作る

`--cases FILE` または `--cases -` で JSON 配列を渡します。`-p` は登録名または JSON ファイルを受け取ります。標準入力はどちらか一方に使います。汎用ルール用の [作例](examples/eval-plain.json) もあります。

```json
[
  {
    "id": "scope-en",
    "lang": "en",
    "rule": "scope",
    "flag": ["I tested Linux.", "It works everywhere."],
    "allow": ["I tested Linux.", "Other platforms remain untested."]
  }
]
```

`flag` と `allow` は別々の原稿です。各配列の最後の要素だけに正解を付けます。`flag` は該当を期待し、`allow` は非該当を期待します。上の例では未検証の範囲だけを変え、前提条件は共通にしています。両方を正しく判定できたときに1組正解です。

- `rule` はプリセットに存在するIDを指定します。`id` は英小文字で始まる重複のない40文字以内の識別子です。英小文字、数字、ハイフン、アンダースコアが使えます。`lang` には `ja` や `en` などを入れます。集計では表記を区別します。
- 要素は判定単位ごとに分けます。要素間は通常は改行、対象ルールが段落単位なら空行でつなぎます。最後の要素は前後の空白を除き、ルールが評価できる一つの区間にしてください。複数の文に分かれるなど、対象と一致しない場合は送信前に停止します。
- UTF-8 で最大1 MiB、1〜256組です。各原稿は最大32 KiB、1〜512要素です。根拠ファイルを要求する `context: evidence` はこの評価では使えません。
- 閾値を調整するための例と最終評価に使う例を分けると、特定の言い回しへの依存を確認できます。

## 結果を読む

`results[].score_kind` は組み込みルールが `heuristic`、決定モデルが `p_yes` です。`targets[].probability` は、前者ではルールが付けた強さ、後者では質問への肯定確率です。しきい値や判定値の意味は実装によって異なります。誤検出数、見逃し数、組正解率で性能を比較してください。

`results[].metrics` の `overall`、`by_rule`、`by_language`、`by_rule_language` に以下の指標が入ります。すべての反復を合計し、ラベル付きの対象と指定ルールだけで集計します。`probability >= threshold` を該当とします。`observe` のルールも同じ扱いです。

| フィールド | 意味 |
| --- | --- |
| `tp`、`fn` | `flag` の正解数と見逃し数 |
| `tn`、`fp` | `allow` の正解数と誤検出数 |
| `precision` | 適合率 TP / (TP + FP)。該当判定が0件なら `null` |
| `recall` | 再現率 TP / (TP + FN) |
| `f1` | 2TP / (2TP + FP + FN) |
| `pair_accuracy` | `correct_pairs / pairs`。1組の両方が正解した割合 |
| `flip_rate` | `flips / flip_trials`。同じ対象の連続する反復間で判定が変わった割合。1巡だけなら `null` |

例として正例をすべて拾う一方で、対照例もすべて該当とした場合、再現率は1、適合率は0.5、組正解率は0です。各割合は0〜1で、百分率にするには100倍します。組み込み例は少数の動作確認用データです。実際の文章での検出率や AI が執筆した確率は推定できません。

`results[].timing` は各原稿の実行時間の合計、中央値、95パーセンタイルをミリ秒で示します。`total_ms` は事前計画を除き、再計画や通信なども含みます。登録モデルではセッション準備時間を別途 `setup_ms` に記録します。モデルの初回ロードが最初の原稿の実行時間に含まれる場合があります。`usage` はプロバイダーが報告したトークン数の合計です。一つでも不明なら `known` は `false`、入力と出力トークンは `null` です。比較の記録には `cases_sha256`、各 `policy_sha256`、モデル名、登録モデルの `model_digest` を残してください。モデル名が同じでも配信側の更新で結果が変わる場合があります。
