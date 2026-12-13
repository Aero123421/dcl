# 判定プロバイダー

既定の `local` では `--offline` で組み込み検査や登録済みのモデルを端末内で実行できます。[直接ロードするモデルの登録方法](MODEL.md) を参照してください。クラウドを選ぶと、判定対象、周辺の文脈、ルールの質問文が選んだサービスへ渡ります。根拠データを指定した場合は、その内容も送信されます。短い範囲を判定する場合も、文脈に文書全体が含まれることがあります。出力から本文を省略する設定は送信内容に影響しません。未公開資料を扱う前に、入力の範囲と送信の可否を確認してください。

| 名前 | 既定のモデル | POST 先 | 認証方法 |
| --- | --- | --- | --- |
| `local` | `builtin` | HTTP 通信なし | なし |
| `ollama` | `nimble` | `http://127.0.0.1:11434/v1/systemone` | なし |
| `openai` | `gpt-6-luna` | `https://api.openai.com/v1/decisions` | Bearer |
| `google` | `gemini-decision-1` | `https://generativelanguage.googleapis.com/v1beta/decisions` | `x-goog-api-key` |
| `jev` | `jev-latest` | `https://api.typesafe.ai/v1/systemone` | Bearer |

## 準備

Ollama の互換モードを使う場合は `--provider ollama --local` を指定します。事前に Ollama 0.35.0 以降で `ollama pull nimble` を実行し、サーバーを起動します。`tev1` も指定できます。`clef` と `clef-flash` には 0.35.1 以降が必要です。dcl はモデルを自動ダウンロードしません。ループバックの HTTP 通信には相手の身元を証明する仕組みがないので、端末の共有環境では待受プロセスも確認してください。

クラウド用のキーは `dcl auth login openai` のようにサービスごとに登録します。CI ではサービスに対応する `DCL_OPENAI_API_KEY`、`DCL_GOOGLE_API_KEY`、`DCL_JEV_API_KEY` を実行プロセスに渡せます。環境変数があれば保存済みのキーより優先します。プリセット、コマンド引数、ログにはキーを書かないでください。詳しくは [認証の設定](AUTH.md) を参照してください。

OpenAI と Google では表のモデル名だけを指定できます。Jev は `jev-` で始まる識別子を受け付けます。利用可能なモデルやアクセス権は契約先で確認してください。`jev-latest` のような別名の指すバージョンが更新されると同じ入力でも結果が変わり得ます。

表は dcl の実装に設定した接続先です。クラウドとの結合試験は模擬応答に限られます。実際の利用前に、契約先の API とモデルの利用可否を確認してください。

## 数値の読み方

「この文は適用範囲を断言しているか」という質問の `probability` が `0.82` なら、モデルが「はい」に割り当てた値は 82% です。AI が書いた確率や文書内で該当する文字数の割合は示しません。同じ基準で比較するときはプロバイダー、モデル、質問文、文の区切り方、文脈をそろえ、手元の正解例でしきい値を検証してください。

| サービス | 共有する本文のフィールド | 質問と値の対応 |
| --- | --- | --- |
| OpenAI | `input` | `predicate` の配列を送り、`name` ごとに `probability` を読む |
| Google | `input` | 質問 ID をキーにして `noul` を送受信する |
| Jev、Ollama | `state` | 質問 ID をキーにして `noul` を送受信する |

`confidence` は「いいえ」が強いときにも大きくなり得るため、判定値には使いません。`usage.known` が `false` の場合、入出力トークン数の少なくとも一方を取得できていません。数値がゼロでも無償とは限りません。`usage.model` にはサービスが応答で通知したモデル名が入ります。Google など、応答にモデル名がなければ省略します。

## 失敗時の動作

- 判定先は固定です。環境変数の HTTP プロキシ、Cookie、リダイレクトを使いません。ローカルには API キーを送りません。
- 応答本文は最大 1 MiB です。質問 ID の不足、重複、余分な ID、範囲外の値、判定拒否、想定外のモデルを検出すると、その呼び出しの結果全体を破棄します。未判定を 0% として採用することはありません。
- アダプターは失敗したリクエストの自動再試行や別サービスへの切り替えを行いません。エラーには本文やキーを含めません。タイムアウト時にも送信済みの分は課金される可能性があります。

## 検証と公式資料

`go test -run '^TestDecision' ./...` は Go の HTTP 通信をテスト用の応答で置き換えます。送信先、ヘッダー、質問と応答の対応、欠損や拒否の扱いをネットワーク接続なしで検証します。実サービスの疎通、利用権限、判定精度、課金額はこの試験の対象外です。

- [Ollama の準備](https://docs.ollama.com/capabilities/decision) と [System One API](https://docs.ollama.com/api/systemone)
- [OpenAI Decisions](https://developers.openai.com/api/docs/guides/decisions) と [Create a decision](https://developers.openai.com/api/reference/resources/decisions/methods/create)
- [Google Decisions API](https://aistudio.google.com/docs/decisions-api.md) と [Create a decision](https://aistudio.google.com/api-reference/decisions/create-decision)
- [TypeSafe の判定値](https://docs.typesafe.ai/primitives) と [API スキーマ](https://api.typesafe.ai/openapi.json)

