# ローカル判定の追加ランタイム

登録済みの重みを同じ端末で読み込み、標準入出力で dcl と接続します。サーバーやポートの設定はありません。通常の検査ではコマンドの終了まで、連続検査ではセッションが閉じるまでモデルを再利用します。

このフォルダの `decide.py` は Python を使う場合の実装です。モデル本体、Python、LibLayaX、MLX-VLM は ZIP に含みません。モデルとソフトウェアは信頼できる配布元から事前に入手し、ライセンス、版、配布元のチェックサムを確認してください。初期設定時のダウンロードには通信が必要です。以下のコマンド例は macOS / Linux のシェル向けです。パスは自分の環境に合わせてください。

## 1. Laya を CPU で動かす

LibLayaX は Laya の第三者製 C ライブラリです。通常は [モデル管理の手順](../MODEL.md) に沿って `--python` を省略し、ネイティブ実装を利用します。以下は Python 経由を明示的に選ぶ例です。Python 3.10 以降の標準ライブラリだけで C API を呼べます。

1. [LibLayaX の配布ページ](https://github.com/DaragonTech/LibLayaX/releases/tag/v1.0.15) で利用する OS と CPU に対応したライブラリを用意します。ファイル名は Linux では `liblaya.so`、macOS では `liblaya.dylib`、Windows では `laya.dll` です。CPU が AVX2 に対応していない場合は、CPU に適合する配布版を選択してください。
2. [Laya モデル](https://huggingface.co/convaiinnovations/laya/tree/ed6524f5ce8961e6b8dbd25004fa9b8ac8e80ec5/multilingual) の多言語版を取得します。Hugging Face の `hf` コマンドがある場合、次の例では実行に必要なファイルだけを選べます。

```sh
hf download convaiinnovations/laya \
  --revision ed6524f5ce8961e6b8dbd25004fa9b8ac8e80ec5 \
  --local-dir "$HOME/models/laya" \
  --include "multilingual/model.safetensors" "multilingual/rl_agent_config.json" \
    "multilingual/encoder/config.json" "multilingual/tokenizer/tokenizer.json" \
    "multilingual/tokenizer/tokenizer_config.json"
```

3. `rl_agent_config.json` があるディレクトリを指定します。ライブラリはモデルのディレクトリの外に置いてください。

```sh
dcl model add laya-py --runtime liblayax \
  --path "$HOME/models/laya/multilingual" \
  --library "$HOME/lib/liblaya.so" \
  --python "$(command -v python3)"
dcl model inspect laya-py --verify
dcl check --offline --model laya-py --all draft.md
```

Python 経由では CPU を最大 4 スレッド使い、1 回に最大 8 問ずつ処理します。多言語版では本文と 1 問の合計に 1,024 トークン、質問部分に最大 256 トークンの上限があります。記号や内部の書式にもトークンを使います。長文を黙って切り捨てずに検査を中断します。全文を必要とするルールでは、長文に対応するモデルを選んでください。

## 2. Apple Silicon で d1-2B を動かす

専用の Python 環境を作り、[公式の MLX 版](https://huggingface.co/LiquidAI/d1-2B-MLX-8bit) を入手します。ここでは MLX-VLM の API を確認した版を指定しています。

```sh
python3 -m venv "$HOME/.venvs/dcl-mlx"
PYTHON="$HOME/.venvs/dcl-mlx/bin/python3"
"$PYTHON" -m pip install 'mlx-vlm==0.8.4'
"$HOME/.venvs/dcl-mlx/bin/hf" download LiquidAI/d1-2B-MLX-8bit \
  --revision 3247d0483b11e5da31fa10e7979c23252fbe3580 \
  --local-dir "$HOME/models/d1-2b-8bit" \
  --include '*.json' '*.safetensors' '*.jinja' 'LICENSE'
dcl model add d1-8bit --runtime mlx \
  --path "$HOME/models/d1-2b-8bit" --python "$PYTHON"
dcl model inspect d1-8bit --verify
dcl check --offline --model d1-8bit --all draft.md
```

`d1-2B` の MLX 版で `model.system_one` を利用し、1 回に最大 16 問を渡します。検査はテキストと二値質問に限定しています。確率補正用の `calibration.json` と `processor_config.json` を元のモデル配布物から一緒にコピーしてください。量子化や実行環境の変更で確率が変わることがあります。手元の評価例でしきい値を確認してください。

## 3. 同じモデルで続けて検査する

```sh
dcl session --offline --model laya-py --stdio <<'JSONL'
{"id":"first","text":"I tested one setup. This works in every environment."}
{"id":"second","text":"The test passed in the one setup I tried."}
JSONL
```

入力は 1 行 1 原稿の UTF-8 JSON です。終了するには標準入力を閉じます。モデルを変える場合は別のセッションを開始します。

上の例は連続して応答が得られるかを確かめるためのものです。Linux x86-64 で下記の多言語モデルを使った試験では、1 件目の過度な一般化に対して `scope` の最大値は 44.18% で、既定のしきい値には届きませんでした。手元の原稿で見逃しと誤検出の両方を確認し、用途に合わせてルールを調整してください。

## エラーと信頼の範囲

| 内部での失敗 | 確認すること |
| --- | --- |
| `dependency` | Python 本体やライブラリのパス、OS と CPU、MLX-VLM の版、LibLayaX の API 版 1 |
| `model_load` | 重み、トークナイザー、設定ファイルの欠落、モデルの種類、メモリ不足 |
| `context_limit` | 質問の長さ、選んだ文脈の長さ、モデルの入力上限 |
| `invalid_request` / `invalid_response` | dcl と実行環境の版、質問 ID、応答形式 |
| `inference` | モデルの互換性と利用可能メモリ。短い公開例でも失敗するかを確認する |

検査中に別モデルへ切り替えたり、不完全な結果を 0% として扱ったりしません。モデルのコードを動的に読み込む機能と Hugging Face のオンライン取得を無効化し、Python のソケット接続も制限します。Python パッケージやネイティブライブラリはローカルでコードを実行します。OS レベルの通信隔離が必要な環境では端末側でも制限を適用してください。モデルのチェックサムはインストールした Python パッケージ全体の真正性を保証するものではありません。

## 開発者向け試験

ソースのルートで実行します。通常は外部ライブラリを模擬し、依存関係の不足、エラー、値の範囲、モデルの再利用、ログを含まない応答を検査します。次の 2 つの環境変数を設定した場合だけ、ローカルの実モデルを追加で読み込みます。

```sh
python3 -I -B runtimes/test_decide.py -v
DCL_TEST_LAYA_DIR="$HOME/models/laya/multilingual" \
DCL_TEST_LAYA_LIB="$HOME/lib/liblaya.so" \
python3 -I -B runtimes/test_decide.py -v
```

Linux x86-64 では、LibLayaX 1.0.15 と上記の多言語モデルで二値質問、複数バッチの連続処理、長すぎる入力の拒否を確認しました。MLX 版は配布パッケージの API と模擬試験を確認しました。Apple Silicon 実機での精度や速度は未測定です。

- [LibLayaX C API](https://github.com/DaragonTech/LibLayaX/blob/v1.0.15/laya.cpp/capi/laya_c.h)
- [LibLayaX の入出力と制限](https://github.com/DaragonTech/LibLayaX/blob/v1.0.15/docs/requests.md)
- [MLX-VLM 0.8.4](https://pypi.org/project/mlx-vlm/0.8.4/)
