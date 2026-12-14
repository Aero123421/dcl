# オフラインで文体を点検する

`builtin` は、Go 本体に組み込んだ日本語・英語の簡易検査です。モデルのダウンロード、サーバー、API キーは不要です。定型句や表記の一致を検査し、指摘箇所を原稿の中から切り出せます。

```sh
dcl check --offline --profile builtin --text examples/before.txt
dcl check --offline --profile builtin --all examples/after.txt
dcl check --offline --profile builtin -p plain-language --text draft.md
```

最初の例では修正対象が見つかり、終了コードは 1 です。`--text` を付けた場合だけ、原文と一致箇所の抜粋も表示します。原稿は自動で変更されません。

## 表示される数値

`score_kind` は `heuristic` です。`probability` は共通 JSON の欄名で、ここには一致した条件ごとに決めた 0～1 の値が入ります。`percent` はその 100 倍です。たとえば 95% は、強い条件に一致したときの点数です。正しい指摘である確率や AI による執筆の確率を表しません。

| プリセット | 項目 | 点数の決め方 |
| --- | --- | --- |
| security-report | scope | 「すべての環境」などの広い主張に 55%。それ以前または同じ文に検証範囲の限定や未確認の記述があれば 95% |
| security-report | filler | 文頭の決まった前置きに 95% |
| security-report | repeat | 空白と末尾の一部の句読点を整理して一致した再出の文に 100%。回数や時間に関する限られた言い換えに 86% |
| plain-language | ambiguous | 直前の文に候補が複数あるように見え、対象文が代名詞で始まる場合に 80% |
| plain-language | undefined | 内蔵の短い用語集にある語が初めて現れ、その場に定義らしい形がない場合に 90% |

条件に当てはまらなければ 0% です。同じ検査単位の同じ項目に複数の一致があれば、最高点のうち最初のものを示します。`by_rule.flagged_percent` は、しきい値以上だった検査単位の割合です。

## 原文の位置を確認する

対象文全体の位置は `units[]` に、一致した部分は `units[].results[].match` に入ります。`start_byte` は原稿先頭を 0 とした UTF-8 バイト位置、`end_byte` は範囲の直後です。行と列は 1 から数えます。

> I tested one setup. This works in every environment.

この例では第 2 文の `scope` が 95% になります。`[34, 51)` が `every environment` に対応します。位置を指定して再確認する場合も、前後の文を含む元の原稿全体を渡します。

```sh
printf '%s' 'I tested one setup. This works in every environment.' | dcl check --offline --profile builtin --bytes 34:51 --text -
```

- 先に原稿内の文を調べ、指定範囲に収まる一致だけを表示します。語句の途中で範囲を切ると結果に出ません。検査できる文は最大 16,384 文です。質問数の上限も適用されます。
- `--reuse` で同じ原稿の結果を指定した場合も、一致箇所は原稿から再確認します。組み込み検査は原稿が変わると全項目を再検査します。
- 引用、否定、仮定を除く処理は簡易的です。別の対象についての限定や、離れた場所にある定義を取り違える場合があります。未知語、専門的な言い換え、事実関係の正しさまでは判定できません。

## 別のモデルに切り替える場合

しきい値とアクション、プリセット全体の検査単位を変更できます。独自の質問文、個別ルールの構成変更、根拠資料との照合には、対応するローカル決定モデルまたはクラウド API を明示的に選んでください。組み込み検査は未対応の設定をエラーとして返します。

```sh
dcl eval --offline --provider local --model builtin --all
dcl eval --offline --provider local --model builtin -p plain-language --cases examples/eval-plain.json
```

同梱の評価例は手書きの規則を開発する際にも使っています。実際の原稿での精度を見積もる場合は、評価例と異なる文章を用意してください。
