# dcl の認証情報

クラウドごとに1個のキーを設定できます。端末内で実行するモデルと Ollama のループバック接続にキーは不要です。OS の保存領域には現在の利用者の権限でアクセスします。認証設定で外部の判定 API を呼び出すことはありません。

## 画面から登録する

`dcl tui --keys` を開き、サービスを選択して Enter、キーを貼り付けて Enter で保存します。既存のキーは更新されます。確認するには一覧で `c`、削除するには `d` のあと「この端末から削除」を選んで Enter を押します。判定先の設定を変えずに登録できます。[画面の操作方法](TUI.md)

## コマンドで登録・確認・削除

```sh
dcl auth login openai
dcl auth status openai
dcl auth status
dcl auth logout openai
```

`openai` の箇所には `google` または `jev` も使えます。端末で `login` を実行すると、非表示の入力欄でキーを受け取ります。既存の同じプロバイダ用のキーは更新されます。キーはコマンドライン引数、原稿、プロンプト、プリセットやポリシーに書かないでください。

秘密管理ツールの出力を登録する場合は、パイプの右辺に `dcl auth login google --stdin` を指定します。単一のキーだけを渡し、出力ストリームを閉じてください。1〜1024バイトの空白なしのASCII可視文字と、末尾の省略可能な改行1個が対象です。対話端末での `--stdin` は拒否します。

`status` は使用するローカルの認証元を JSON で返します。キーの表示、権限、課金枠、有効期限の確認は行いません。OS によっては保管庫を開くための確認画面が出ます。`logout` はそのプロバイダについて dcl が OS に登録した値のみを削除します。発行元での失効操作と環境変数の解除は別に必要です。

## OS ごとの保存先

| OS | 保存先 | 注意事項 |
| --- | --- | --- |
| macOS | Keychain の汎用パスワード | `/usr/bin/security` に標準入力から渡します。登録後の読み取り確認でOSが承認を求めることがあります。読み取りを拒否した場合にはすでに項目が作成されている可能性があります。 |
| Windows | 資格情報マネージャーの汎用資格情報 | 現在のユーザーの同一PC内に保存。Win32 の CredWriteW・CredReadW・CredDeleteW を使用します。 |
| Linux | Secret Service | `/usr/bin/secret-tool` と、現在のユーザーのデスクトップセッションで利用可能な Secret Service が必要です。Debian 系のユーティリティ名は `libsecret-tools` です。 |

dcl の保管名は `org.dcl.decisions.v1` とプロバイダ名の組み合わせです。保管庫を使用できない場合は処理を中止します。平文ファイルへの代替保存はしません。

## CIや一時実行

CIのシークレット管理機能から、実行するプロセスへ必要な変数だけを渡してください。これらの変数はOSの保存値より優先され、空または形式が不正ならエラーになります。自動保存はしません。

| プロバイダ | 専用環境変数 |
| --- | --- |
| openai | `DCL_OPENAI_API_KEY` |
| google | `DCL_GOOGLE_API_KEY` |
| jev | `DCL_JEV_API_KEY` |

`auth status` が `environment` の場合、保存値を削除しても変数が優先されます。通常の `OPENAI_API_KEY` などは参照しません。環境変数は実行環境や子プロセスから参照できる場合があります。必要なジョブだけに限定し、シェル履歴やCIログには出力しないでください。

OS 保管庫は同じユーザー権限で動くすべてのプロセスの分離を保証するものではありません。AI に認証情報を直接渡す必要はありません。APIの利用範囲、実行ユーザーや環境の分離は呼び出し元で管理してください。

## 参考

- [Apple security(1)](https://github.com/apple-oss-distributions/Security/blob/main/SecurityTool/macOS/security.1)
- [Microsoft CREDENTIALW](https://learn.microsoft.com/en-us/windows/win32/api/wincred/ns-wincred-credentialw)
- [secret-tool(1)](https://manpages.debian.org/bookworm/libsecret-tools/secret-tool.1.en.html)

