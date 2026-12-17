# active-lens

Mac を実際にどれくらい操作していたかを記録・可視化する。ただし**「何を操作したか」は
一切記録しない**。

active-lens は OS から内容を含まない活動シグナル（最後の入力からの経過秒・画面電源・
画面ロック）をポーリングし、1 日を 3 状態に分類します。

- **操作中 (operating)** — 起きてる・画面ON・閾値以内に入力あり
- **閲覧のみ (present)** — 起きてる・画面ONだが直近の入力なし（視聴・閲覧）
- **離席 (away)** — 画面OFF・ロック・システムスリープ

キーストローク・マウス座標・最前面アプリなどは一切見ません。Accessibility や
Input Monitoring の権限は不要で、ネットワークアクセスもありません。

本リポジトリは CLI エンジンです。データを可視化するメニューバー GUI（Swift）は姉妹
プロジェクトで、`claude-usage-lens` / `claude-usage-lens-gui` と同じ構成です。

> **対応環境:** macOS / Apple Silicon（darwin/arm64）専用。

## 仕組み

常駐デーモンが _interval_ 秒ごとに活動状態をサンプリングし、生の
`(timestamp, state)` 行をローカル SQLite に追記します。集計は生サンプルから算出する
ため、閾値やギャップ上限を後から変えて再集計できます。

連続する 2 サンプル間の時間は、手前のサンプルの状態に `max_gap` を上限として帰属し
ます。それを超えるギャップはデーモンが動いていなかった（システムスリープ）ことを
意味し、超過分は **離席** に帰属します。最初と最後のサンプル間の全秒が漏れなく配分
されます。

## インストール

```sh
make build            # -> dist/active-lens （go build は直接使わない）
cp dist/active-lens ~/bin/active-lens   # PATH の通った場所へ
```

ログイン時のバックグラウンド計測を有効化：

```sh
active-lens install   # daemon を実行する launchd LaunchAgent を登録
```

`install` は現在のバイナリのパスを LaunchAgent に登録します。配置したい場所から
インストールしてください。

## 使い方

```
active-lens daemon                 常駐サンプラー（通常は launchd 経由）
active-lens now      [--json]      いま続いているセッション
active-lens today    [--json]      今日の 操作中/閲覧のみ/離席 合計
active-lens timeline [flags]       勤務ログ：始業/終業/休憩を日別に
active-lens report   [flags]       期間集計
active-lens export   [flags]       生サンプルのエクスポート（--format csv|json）
active-lens status   [--json]      デーモン状態・DBパス・直近サンプル
active-lens doctor                 設定・シグナル・デーモンの健全性診断
active-lens mcp                    記録を AI エージェントに読ませる（読み取り専用の MCP サーバー）
active-lens install | uninstall    ログイン用 LaunchAgent の登録/解除
active-lens version
```

### セッションと論理日

**セッション**とは、途切れずに続いた一連の作業です。`work.session_gap_minutes`
（既定 4 時間）以上の離席——一晩の睡眠、午後の外出——でセッションは終わります。
それより短い離席はセッションの内側に留まり、`work.break_minutes`（既定 10 分）
以上のものが**休憩**、それより短いものは連続稼働に畳み込まれます。*操作中* と
*閲覧のみ* の両方を「在席」とみなします。

**席を立ったとき。** 入力が止まったまま画面が消え（またはロックされ）、1 分以上そのまま
だった場合、その直前の無入力——`work.idle_before_away_minutes`（既定 10 分）まで——は
離席に数えます。画面のタイマーが切れた時点では、もう席にいなかったからです。それより長い
無入力（動画や会議で画面が保たれていた）は *閲覧のみ* のままで、画面が 1 分以内に戻った
場合も同じです。設定は画面スリープの時間に合わせてください。`0` で無効になります。
[ADR 0003](docs/ja/adr/0003-idle-before-away.ja.md) を参照。

**不在の途中で少し触れたとき。** 前後を `break_minutes` 以上の離席に挟まれた、
`work.brief_visit_minutes`（既定 2 分）以下の活動は、作業に数えません。休憩が続いていた
とみなします。これが無いと、席を立って 3 時間後に 30 秒だけ触れたとき、その 3 時間が
「休憩」になり、セッションの終わりがその時刻まで延びます。`0` にすると、どんなに短い
活動も作業に数えます。[ADR 0004](docs/ja/adr/0004-brief-visit.ja.md) を参照。

セッションは深夜 0 時で分割されません。**論理日**——00:00 ではなく
`work.day_start_hour`（既定 04:00）に始まる日——のうち、それが始まった日へ、
丸ごと帰属します。ですから 00:59 まで続いた夜はその夜のものであり、翌朝は
実際に机に向かった時刻から始まります。セッション間の睡眠は休憩ではなく、
午前と夜のセッションを隔てる 5 時間の空白もまた休憩ではありません。

### 日の区切りが自分のものでないとき（`work.day_boundary`）

上の規則は個人の記録としては正しいものです。22:00 から翌 09:00 までの作業は一晩の
仕事であり、始めた夜へ帰属します。しかし勤務日が他者によって定義されている場合——
一日が 05:00 に始まる勤務先——には誤りになります。05:00 以降の時間が、規則の上では
既に終わっていた日へマージされてしまうからです。

`work.day_boundary` はこの 2 つの読み方を選びます。

| 値 | 境界を貫いたセッション |
|----|------------------------|
| `session`（既定） | 丸ごと保たれ、開始した日へ帰属する |
| `strict` | 境界で切られ、各日にはその日に収まった分だけが計上される |

`strict` では勤務ログと合計台帳が日ごとに一致し、メニューバーの数字は境界で振り出しに
戻り、境界の時点で既に作業中だった日には `continues from previous day`
（JSON では `carried_in`）が付きます。この印には意味があります——そういう日の
`work_start` は境界そのものであって、誰かが実際に机に向かった時刻ではないからです。

どちらのモードも同じ生サンプルを読みます。閾値と境界は導出時に適用されるので、設定を
切り替えれば過去の履歴すべてが読み直され、移行も欠落も発生しません。
[ADR 0002](docs/ja/adr/0002-configurable-day-boundary.ja.md) を参照してください。

### now（いまのセッション）

```sh
active-lens now
active-lens now --json      # GUI のメニューバー向け
```

```
Session  20:44 → 00:59   (open)
  active     3h 53m   (operating 3h 01m, present 52m)
  breaks     2 · 22m
               21:51–22:01 (10m)
               22:30–22:41 (11m)
  today      3h 53m   (2026-07-09)

Currently operating · recording
```

直近の活動からセッションギャップ未満しか経っていなければセッションは `open`、
open だが今まさに離席中なら `paused` です。離席から 30 分の時点では、それが休憩なのか
一日の終わりなのかまだ誰にも言えないので、セッションは open のままです。離席が
ギャップを超えた時点で closed になります。セッションの**開始時刻は決して変わりません**。
変わるのは `open` だけです。

### timeline（勤務ログ）

生サンプルから、論理日ごとに **いつ** マシンに向かっていたか——各セッションの始業・
休憩・終業——を再構成します。

```sh
active-lens timeline                                   # 直近7日
active-lens timeline --days 30                         # 直近30論理日
active-lens timeline --month                           # 当月（今まで）
active-lens timeline --last-month                      # 前月（1 か月分）
active-lens timeline --since 2026-07-01 --until 2026-07-08
active-lens timeline --json                            # GUI 向け
```

```
2026-07-09   20:44 → 00:59 (+1d)   active 3h 53m   · 2 break(s) 22m
    break 21:51–22:01 (10m)
    break 22:30–22:41 (11m)

2026-07-10   07:26 → 10:42   active 2h 40m
```

`(+1d)` は深夜 0 時をまたいで終わったセッションを示します。`strict` のときはヘッダに
その旨が出ます（既定の規則は告知しません。これまでのログがすべてそれで導出されて
きたものだからです）。`strict` では境界を跨いだ日に `continues into next day` /
`continues from previous day` が付き、切断が几帳面な始業・終業と取り違えられることが
ありません。`--json` 出力には各日の色付きスパン（タイムライン表示用）、`sessions` と
`blocks`、導出した `work_start` / `work_end` / `breaks`、そして
`carried_in` / `carried_out` が含まれます。`--since` の日付を自分で計算するより
`--days N`・`--month`・`--last-month` を使ってください。境界を含めて論理日で範囲を解決します。

`--month` は当月の最初の論理日の始まりから今までを対象にします。月は論理日の月です。
`day_start_hour = 4` で 1 日の 02:00 に実行すると、まだ前月の最終日の中にいるので、
前月が表示されます。既定の `day_boundary = session` では、月の最終日の夜に始まった
セッションは、日と同じく丸ごとその月に入ります。`report --month` は秒をその秒が
あった場所で数えるので、月の端で両者が食い違うことがあります。

`--last-month` は当月の前の月を 1 か月分、その月の最初の論理日の始まりから当月の
最初の論理日の始まりまでを対象にします。「当月」は `--month` と同じなので、1 日の
深夜は前々月になります。`--month` と `--last-month` は互いに、また `--since`・
`--until`・`--days` とも同時には使えません。

### report / today

```sh
active-lens today
active-lens report --since 2026-07-01 --until 2026-07-08
active-lens report --month          # 当月（今まで）
active-lens report --last-month     # 前月（1 か月分）
active-lens report --json           # GUI 向けの機械可読出力
```

`--until` は当日を含みます。フラグ無しの `report` は直近 7 日間を対象にします。
`--month`・`--last-month` は `timeline` と同じ範囲です。
日バケットは論理日なので、01:00 に叩いた `today` は、いま自分がその只中にいる夜を
そのまま報告します。時間帯ヒートマップは実時刻の時間帯を保ちます。

なお `report` は各**秒**をそれが属する論理日へ、`timeline` は各**セッション**を
それが始まった日へ帰属させます。両者はセッションが `day_start_hour` を貫くときにのみ
食い違い、徹夜は `timeline` では開始日に全量が乗り、`report` では 2 日に分かれます。
これは稼働ログと合計台帳の差です。`work.day_boundary = "strict"` にすると、セッションも
境界で切られるのでこの差は無くなります。

出力例：

```
Timezone: Asia/Tokyo    Range: 2026-07-02 → 2026-07-09    (41210 samples)

Total    operating 38h 12m   present 9h 05m   away 120h 43m

By day
  2026-07-09   operating 6h 10m   present 1h 20m   away 16h 30m
  ...
```

### export

```sh
active-lens export --format csv  --since 2026-07-01 > activity.csv
active-lens export --format json --since 2026-07-01 > activity.json
```

### MCP サーバー

`active-lens mcp` で、記録をエージェントが stdio 経由で読めます
（[ADR 0006](docs/ja/adr/0006-mcp-server.ja.md)）。エージェントが読んだ内容はモデルの
提供者へ渡ります。登録する前に[プライバシー](#プライバシー)を読んでください。

```bash
claude mcp add active-lens -- active-lens mcp
```

クライアントの設定ファイルに書く場合は次のとおりです。デスクトップアプリはシェルの
`PATH` を見ないことがあるので、フルパス（`which active-lens`）で書きます：

```json
{
  "mcpServers": {
    "active-lens": { "command": "/opt/homebrew/bin/active-lens", "args": ["mcp"] }
  }
}
```

| ツール | 答えるもの |
|------|---------|
| `get_now` | いまの状態、記録が動いているか、最も新しいセッションとその休憩 |
| `get_report` | 期間（366 日まで）の合計。全体・日ごと・時間帯ごと |
| `get_timeline` | 31 日までの勤務ログ。日ごとの開始・終了・セッション・休憩 |
| `get_usage` | 説明書: 引数、日の数え方、誤りの表（操作時間そのものではない） |

- **読むだけです。** サンプルの採取、ファイルの書き込み、通信はしません。書き込みを
  禁じたサンドボックスの中でも動きます。記録するのは、これまでどおり daemon です。
- 数字は、同じ設定での `now`・`report`・`timeline` と同じものです。`timeline --json` の
  細かい区間は返しません。描画のためのもので、大きさの大半を占めるからです。
- サンプルが届かなくなっているときや、記録が始まる前の期間を尋ねたときは、応答がそう
  伝えます。

## 設定

`~/Library/Application Support/active-lens/` に任意の `config.toml`
（[`config.example.toml`](config.example.toml) 参照）。全キー optional：

| キー | 既定 | 意味 |
|-----|------|------|
| `sampling.interval_seconds` | `15` | デーモンのサンプリング間隔 |
| `sampling.active_threshold_seconds` | `30` | 操作中/閲覧のみ を分けるアイドル閾値 |
| `sampling.max_gap_seconds` | `interval × 3` | ギャップ上限。超過は離席（スリープ）扱い |
| `work.break_minutes` | `10` | セッション内で休憩とみなす最小離席（分） |
| `work.session_gap_minutes` | `240` | セッションを終わらせる離席（分）。`break_minutes` より大きいこと |
| `work.idle_before_away_minutes` | `10` | 画面が消える直前の無入力を離席に数える上限（分）。画面スリープの時間に合わせる。`0` で無効 |
| `work.brief_visit_minutes` | `2` | 休憩と休憩のあいだの、この長さ（分）以下の活動は作業に数えない。`0` で無効 |
| `work.day_start_hour` | `4` | 論理日が始まるローカル時刻。`0` でカレンダー日 |
| `work.day_boundary` | `"session"` | `"session"`: セッションは開始した日に留まる。`"strict"`: 境界で切られ、各日にその日の分だけが計上される |
| `storage.db_path` | データディレクトリ | サンプル保存先。iCloud/Dropbox 配下で緩い同期 |

解決値は `active-lens doctor` で確認できます。知らないキーはエラーになるので、綴りを間違えた設定が
黙って既定値のままになることはありません。

## プライバシー

active-lens が読むのは次の 3 つだけです：

- 最後の入力イベントからの経過秒（数値ひとつ）
- 画面がスリープ中か（真偽値）
- 画面がロック中か（真偽値）

キーコード・座標・ウィンドウ/アプリ名・その他いかなる内容も読みも保存もしません。
データベースにはタイムスタンプと 3 状態のラベルのみが入ります。active-lens 自身が
どこかへ送ることはありません。

**`active-lens mcp` をエージェントに登録すると**、エージェントが読んだ内容は、その
エージェントが使うモデルの提供者へ渡ります。渡るのは、尋ねた期間について、Mac の前に
いた時刻と離れていた時刻、そして合計です。記録の最初と最後の時刻も付きます。設定の誤りを
伝えるときは、設定ファイルのパスが入ります。登録しなければ何も変わりません。キー入力・
座標・アプリ名は、もともと記録していないので渡りません。どのツールを呼ばせるか、呼ぶ前に
確認するかは、エージェント側の設定で決めます。

## 制限

- 入力ベースのため、無操作での動画視聴は **閲覧のみ**、完全に無操作で画面が
  スリープすると **離席** になります。
- 離席直後、画面が自動スリープするまでの間のサンプルは **閲覧のみ** として記録されます。
  集計時に、画面が消えて 1 分たった時点でその区間を離席に数え直します
  （`work.idle_before_away_minutes`）。そのため、進行中のセッションの終わりと実働時間は、
  席を立ったあとで最大その分だけ戻ります。画面スリープが設定値より長い場合、その区間は
  閲覧のみのままです。
- 休憩と休憩のあいだに 2 分以下で済ませた作業（すぐ返した返信など）は数えられません
  （`work.brief_visit_minutes`）。通りがかりに触れただけの場合と区別する信号がありません。
- 10 分未満の無入力は、席を外していたのか読んでいたのか区別できません。読んだ直後に
  画面をロックして席を立つと、その読んでいた時間も離席になります。
- DB を iCloud/Dropbox 配下に置く場合、単一の書き込み者（1 台のデーモン）を前提と
  します。複数デバイスからの同時書き込みは想定しません。

## 開発

```sh
make test    # go test ./...
make vet     # darwin(cgo) + linux スタブのコンパイル確認
```

cgo が必要です（CoreGraphics シグナルブリッジ）。SQLite は pure-Go
（modernc.org/sqlite）なので、cgo はその 1 パッケージに限定されます。

## ライセンス

MIT — [LICENSE](LICENSE) 参照。
