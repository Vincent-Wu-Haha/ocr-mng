# OCR Management

GitHub / Gitea 上の Pull Request を Open Code Review CLI で自動レビューし、結果を PR コメントとして投稿する管理 WebUI。

## Language

**Open Code Review (OCR)**:
Alibaba 製の AI コードレビュー CLI（`alibaba/open-code-review`）。Git diff を LLM に送り、構造化されたレビュー結果を生成する。
_Avoid_: OpenCodeReview（曖昧な総称）, ocr（CLI コマンド名との混同）

**Review Manager**:
本リポジトリ（`ocr-mng`）が提供するシステム全体。Repo 登録、設定管理、PR ポーリング、OCR 実行、コメント投稿を担う。
_Avoid_: OCR Manager, ocr-mng（実装名）

**Review Trigger**:
Pull Request に対して OCR レビューを起動する条件。Label が新たに付与された瞬間に 1 回実行し、UI からの手動再レビューでも起動できる。手動トリガーは HTTP リクエスト処理中に `pending` Review Run を DB へ同期的に作成してから応答する（インメモリチャネルだけに載せない）。
_Avoid_: ポーリングトリガー, 自動レビュー（曖昧）

**Trigger Label**:
Repo ごとに設定する Label 名。Pull Request にこの Label が付いていることが Review Trigger の前提条件になる。
_Avoid_: レビューラベル, ターゲットラベル

**Post-Review Label Removal**:
レビュー完了後、Repo 設定で有効な場合に Trigger Label を Pull Request から外すオプション動作。PAT に Label 変更権限がある Repo のみ実行する。指摘が 1 件以上ある Review Run では従来どおり除去する。Zero-Finding Review では **Zero-Finding Summary Indicator が ✅ のときだけ** 除去する（⚠ の不完全レビューではラベルを残し、再トリガーしやすくする）。
_Avoid_: ラベル自動削除, ラベルクリーンアップ

**Review Comment Mode**:
OCR 結果を Pull Request に投稿する方式。Repo ごとに設定でき、デフォルトは行単位のインラインレビュー。Gitea や PAT 権限不足など投稿できない場合は Markdown 単一コメントへフォールバックできる。
_Avoid_: コメント形式, 投稿モード

**Git Host**:
GitHub または Gitea の API エンドポイント。Registered Repo が属するホスト単位で PAT を保持できる。
_Avoid_: プロバイダー, プラットフォーム（曖昧）

**Registered Git Host**:
Review Manager に明示的に登録された Git Host。API ベース URL、Host PAT、ホスト種別（GitHub / Gitea）を持つ。Registered Repo は必ずいずれかの Registered Git Host に属する。
_Avoid_: リモート, サーバー（曖昧）

**Host PAT**:
Git Host 単位のデフォルト Personal Access Token。同一ホスト上の Registered Repo は、個別 PAT 未設定時にこれを使う。保存時は Review Manager のマスターキーで暗号化される。
_Avoid_: グローバルトークン, 共通 PAT

**Repo PAT**:
Registered Repo に紐づく Personal Access Token。設定されている場合 Host PAT より優先して使う。保存時は Review Manager のマスターキーで暗号化される。
_Avoid_: リポジトリトークン

**Administrator**:
Review Manager WebUI にログインできる単一の運用者。Basic Auth またはセッション Cookie で認証する。
_Avoid_: ユーザー, オペレーター（曖昧）

**Registered Repo**:
Review Manager に登録され、ポーリング・OCR レビューの対象となる Git リポジトリ。Trigger Label や Repo 固有設定を持つ。Administrator 向けの識別表示は `Owner/Name`（例: `acme/app`）とし、内部通番（Repo ID）は表示の主ラベルにしない。登録・編集の入力は Repo URL から Owner/Name を得る。
_Avoid_: 監視対象, ターゲットリポジトリ, リポジトリ名（Owner なしの Name 単独を指す用法）

**Registered Repo Unregister**:
WebUI から Registered Repo の登録だけを Review Manager から取り除く操作。GitHub / Gitea 上のリポジトリ本体・PR・コメントは変更しない。Registered Git Host は残る。DB では Registered Repo 行と、Review Run 履歴・Pull Request Snapshot・暗号化 Repo PAT 等をカスケード削除し、その後 `RM_DATA_DIR` 内の Repo Mirror・Worktree・OCR 出力を清掃する。`pending` または `running` の Review Run がある間は拒否する。
_Avoid_: リポジトリ削除（リモートを消す意）, アンインストール

**Repo URL**:
Registered Repo の登録・編集フォームで Administrator が貼る HTTPS のリポジトリ URL（Web または末尾 `.git` の clone 形）。選択中の Registered Git Host の WebBaseURL（正規化後）配下にあり、接頭辞除去後の path がちょうど Owner と Name の 2 セグメントであるものだけを受け付ける。query と fragment は無視してパースする。userinfo（`user:token@`）付きは受け付けない。識別表示の正本ではなく、保存時に Owner/Name へ分解する。編集時の初期表示は WebBaseURL と Owner/Name から組み立てた HTTPS URL（末尾 `.git` なし）とする。
_Avoid_: Clone URL（入力専用名として単独で使う用法）, リポジトリ名, Owner（フォーム欄としての分割入力）

**Repo Mirror**:
Registered Repo ごとに保持する bare Git リポジトリ。レビュー前に fetch して最新状態を反映する。
_Avoid_: クローン, キャッシュ（曖昧）

**Review Worktree**:
1 回のレビュー実行ごとに Repo Mirror から切り出す作業ディレクトリ。OCR CLI の `--repo` に渡す。
_Avoid_: 作業コピー, チェックアウト（曖昧）

**Poll Interval**:
Registered Repo の Pull Request を Git Host API で確認する周期。グローバルデフォルトがあり、Repo ごとに上書きできる。システム全体で設定可能な最小間隔未満には設定できない。
_Avoid_: フェッチ間隔, スキャン間隔

**Review Run**:
1 回の OCR レビュー実行の記録。対象 Pull Request、受付日時、開始日時、終了日時、成否、投稿先、OCR 出力を含む。受付日時は Review Run が記録され Review Concurrency の空き待ちに入った時刻であり、開始日時（実際に実行が始まった時刻）とは別である。終了日時は実行が `success` / `failed` で終わった時刻である。`pending` は空き待ち、`running` は実行中、`success` / `failed` は終了状態。実行時に使う LLM は LLM Rotation により Registered LLM Provider と Registered LLM Model の組ちょうど 1 つに解決される。解決できた場合はその時点のプロバイダー名・モデル名をスナップショットとして保持する。解決できない（未設定・無効・API キー欠落等）場合は実行開始時に `failed` とする。Administrator 向けに示す Registered Repo の識別（`Owner/Name`）はスナップショットせず、紐づく Registered Repo の現在値を使う（LLM 名のスナップショットとは別）。Administrator 向け一覧では開始日時を主時刻として示し、未開始（`pending`）は空とする（プレースホルダ文言は出さない）。一覧の並びは受付順（新しいもの優先）のままとする。Review Run 詳細では受付日時・開始日時・終了日時を示す（未開始・未終了は空）。UI Language が English のときは Accepted / Started / Finished と対応させる。
_Avoid_: ジョブ, タスク（曖昧）, 作成日時（開始日時または受付日時の意で使う用法）, 実行日時（開始日時との混同）, 開始時刻・終了時刻（開始日時・終了日時と同義の別表記）

**Pending Review Run**:
Review Concurrency の空きを待っている Review Run。SQLite に永続化され、Review Manager Process 再起動後も再スケジュールされる（`running` で中断された Run は再起動時に `failed` 化する）。同一 Registered Repo × 同一 Pull Request に `pending` または `running` が既にあるときは、新たな Review Run を作らない。実行開始時に Git Host から Pull Request を再取得し、その時点の HEAD・base・本文でレビューする（キュー投入時の HEAD に固定しない）。Trigger Label の有無は実行ゲートにはしない。
_Avoid_: キューアイテム, ジョブ（曖昧）

**Pull Request Snapshot**:
Review Trigger 判定と重複防止のため Pull Request ごとに保持する最小状態。Trigger Label の有無のみを持つ。タイトル・本文は含めない（Review Run 実行時に Git Host API から都度取得する）。ラベル遷移（off→on）では、`pending` Review Run の作成に成功してから Snapshot を更新する。
_Avoid_: PR 状態, キャッシュ（曖昧）

**Review Concurrency**:
同時実行できる Review Run の上限。Registered Repo ごとには 1 件までとし、システム全体では UI 設定可能な最大並行数を超えない。`pending` の消化は受付日時昇順の FIFO とし、対象 Registered Repo に既に `running` がある場合はその Run を飛ばして次を選ぶ。LLM Connection Test は Review Run ではないため、この上限の対象外とする。
_Avoid_: ワーカー数, 並列度（曖昧）

**Registered LLM Provider**:
Review Manager に明示的に登録された LLM 接続先。表示名、Provider Key、種別（builtin / custom）、API Base URL、LLM Protocol、暗号化された API キー、Registered LLM Model の台帳を持つ。builtin は OCR 組み込みプロバイダー、custom は自前エンドポイント（API Base URL 必須）。いずれかの LLM Rotation Set（Global または Repo）から参照されているあいだは削除できない（無効化は可）。Git Host（Git プラットフォーム）とは別概念。
_Avoid_: プロバイダー（単独・Git Host と混同）, LLM Backend, Model Endpoint

**Provider Key**:
Registered LLM Provider を Open Code Review の config 上で指す識別子。表示名（Administrator 向けラベル）とも LLM Protocol（API 方言）とも別。builtin では OCR 組み込み名（例: `anthropic`）、custom では `custom_providers` マップのキーになる。builtin で使えるキーの正は Open Code Review 公式 Configuration ドキュメントである（Builtin Provider Preset を参照）。
_Avoid_: provider id（DB の数値 ID と混同）, API Key, LLM Protocol

**Builtin Provider Preset**:
Registered LLM Provider を `kind=builtin` で新規登録するとき、Administrator が選べる Open Code Review 組み込みプロバイダーのテンプレート。正しい Provider Key の一覧は Open Code Review 公式 Configuration ドキュメントが正である。Review Manager は利便のため同名キーの選択肢を提示するが、一覧に無いキーも手入力で許容する（OCR 側での成否は Review Manager が事前検証しない）。新規登録で表示名が空のとき、選んだテンプレートの表示ラベルを名前の初期値にできる。
_Avoid_: プロバイダーテンプレート（custom と混同）, builtin 一覧（実装の静的リストを指す用法）

**LLM Protocol**:
Open Code Review が LLM エンドポイントと話す API 方言。取りうる値は OCR が認めるものに限る（`anthropic` / `openai` / `openai-responses`）。Registered LLM Provider の属性であり、未設定なら API Base URL から決めて台帳に残す。一度入った明示値は、API Base URL だけ変えても自動では付け替えない。
_Avoid_: Protocol（単独・曖昧）, API 種別, wire format

**Provider Model Sync**:
Registered LLM Provider 編集画面は保存済みの台帳を表示する。「再同期」POST でのみ、接続先 HTTP API からモデル識別子一覧を取得して台帳を即時同期する。Review Manager が LLM Protocol に応じてプロバイダー API を直接 GET する（OCR CLI は使わない）。接続情報の解決は LLM Connection Test と同じ（フォーム上の未保存値を優先し、API キーは欄に値があればそれ、空なら保存済みキー）。API Base URL または API キーが無いときは同期をスキップし、手動登録セクションのみ表示する（builtin の OCR 既定 URL は使わない）。取得成功時は API 一覧に対して次を行う: 台帳に無い名前を `source=api`・`enabled=false`・`is_new=true` で INSERT（UI に **New!!** 付与）。既存 `source=manual` 行が API に同名（大文字小文字無視）であれば `source=api` に昇格（`enabled` は保持、New!! は付けない）。`source=api` 行が API 一覧から消えたら DELETE し、参照している LLM Rotation Set からも当該組を除去する（Global が空になることは許容）。同期失敗時は台帳を変更せずエラーを表示する。変更があったときだけ「N 件追加・M 件削除（New!! K 件）」を表示する。0 件追加・0 件削除のときはメッセージを出さない。
_Avoid_: モデル一覧 API, Provider Model Discovery（旧称）, models endpoint（実装名）

**LLM Connection Test**:
Administrator が Registered LLM Provider の登録／編集フォーム（接続フィールドと同じフォーム）から任意で行う疎通確認。保存の成否とは独立（失敗しても台帳更新は止めない）。Provider の有効／無効も見ない（無効のままでもテスト可）。Review Concurrency の枠は消費しない（Review Run ではない）。同フォーム上の未保存の接続値を使い、API キーは欄に値があればそれ、空なら保存済みキー、新規で空ならエラーとする（Confirmation Checkbox のキー削除は保存専用であり、テストでは無視する）。モデルは次のいずれかで決める: 編集かつ有効な Registered LLM Model が 1 件以上あるときはその中から選ぶ（1 件なら自動選択。一時モデル名欄は出さない）。新規、または有効モデルが 0 件の編集では一時モデル名（台帳に書かない）を入力する。候補は描画時点の有効な台帳行とし、モデル台帳の未保存編集は使わない。実行時にも選んだモデルが当該 Provider 配下かつ有効であることを再確認し、欠落・別 Provider・無効なら OCR を呼ばず短い失敗メッセージにする。結果は同フォーム上の単一の成否表示のみとし、履歴や台帳には残さない（入力不足・OCR 起動不可・タイムアウト・接続失敗も同じ表示枠で、文言だけ変える）。成功時は短い固定文言と使ったモデル名程度に留め、モデルの生返答は出さない。失敗時は理由が分かる短いメッセージを出し、API キーそのものは結果に含めない（混入し得る出力はマスクする）。本番の Review Run とは別経路だが、同じ LLM Protocol／接続属性の解決を共有する。
_Avoid_: ヘルスチェック, ping, 疎通テスト（UI 文言以外の正式名にしない）

**Registered LLM Model**:
Registered LLM Provider に属する利用可能モデル 1 件。OCR に渡すモデル識別子と、選択肢としての有効/無効を持つ。`source` は `api`（Provider Model Sync で台帳に載る）または `manual`（Administrator の手動追加）のいずれか。`api` 行は名前の手編集・削除不可（有効/無効のみ）。`manual` 行は名前編集・削除可。同期で新規 INSERT された `api` 行は `is_new` により **New!!** を付け、Administrator が有効化して保存したら外れる。LLM Rotation Set の要素にするには、有効かつその Provider 配下であることが必要。`manual` 行はいずれかの LLM Rotation Set から参照されているあいだは削除できない（無効化は可）。`api` 行は API 一覧から消えたとき同期で DELETE され、Rotation からも除去される。実行開始時に無効なら LLM Rotation のスキップ対象。
_Avoid_: モデル（単独・曖昧）, Provider Model, モデルプール（LLM Rotation Set を指す用法）

**LLM Rotation Set**:
Review Run に割り当てる候補となる、Registered LLM Provider と Registered LLM Model の組の集合。要素は組単位であり、同一 Provider 内の Model だけに限定しない（Provider 跨ぎを許す）。実行時には集合からちょうど 1 組を選ぶ。要素数 1 は従来の単一組指定と同一。同一集合内で同じ組の重複は許さない。モデル名文字列のリストではない。Global OCR Settings と Repo OCR Overrides の LLM 指定の正本はこの集合であり、単一組専用の別概念は置かない。Administrator が並べた順は編集都合であり、LLM Rotation の選択には使わない。
_Avoid_: モデルプール, モデルリスト, プロバイダプール（組を無視して Provider だけを回す用法）, デフォルト組（集合と別物として扱う用法）, 順序付き集合（並びが選択順であるかのように読む用法）

**LLM Rotation**:
LLM Rotation Set から Review Run 用の組ちょうど 1 つを選ぶこと。戦略は random 一本（round-robin は置かない。戦略切替も置かない）。選択は Review Run の実行開始時（`pending` → `running`）に 1 回だけ。使える組の中から一様ランダムに 1 つ選ぶ。重み付けはしない。各 Review Run は独立であり、連続して同じ組が当たることがある。使える組が無ければ Review Run は `failed`。同一 Review Run 内のフェイルオーバー再実行はしない。次に試す位置などの選択状態は持たない。
_Avoid_: モデルローテーション（組ではなく Model 名だけを回す用法）, フェイルオーバー（同一 Review Run 内の再実行）, round-robin（廃止した戦略）, LLM Rotation Cursor（廃止した round-robin 用の状態）

**Global OCR Settings**:
Review Manager が保持する Open Code Review CLI 向けのグローバル LLM 設定。正はデフォルトの LLM Rotation Set（1 組以上）であり、レビュー実行時に OCR の config へ反映される。Administrator は WebUI で複数組を編集できる。台帳モードでは集合が空であってはならない。集合のクリア（空への戻し）は不可（別の集合への入替のみ）。
_Avoid_: グローバル設定（曖昧）, Global OCR Config JSON

**Repo OCR Overrides**:
Registered Repo ごとに Global OCR Settings を上書きするレビュー実行パラメータ。LLM Rotation Set、カスタムルール、OCR Requirement、Review Background File、Review Language を含む。LLM の上書きは集合単位（空＝Global の LLM Rotation Set に従う、1 組以上＝Repo の集合で Global を完全置換。Global との結合や差分上書きはしない。要素の片方だけ欠けた組は不可）。Administrator は WebUI で複数組を編集でき、空に戻すと Global に従う。
_Avoid_: Repo 設定（曖昧）

**Review Background**:
Review Run 実行時に Open Code Review CLI の `--background` に渡す結合済みテキスト。先頭に PR Description Context、続けて Registered Repo の OCR Requirement（空でなければ）を結合する。言語別のデフォルト requirement は注入しない。セクション見出しと Title/Body ラベルは Review Language に合わせる。Review Background File とは独立で、両方あるときは OCR 側でインライン（Review Background）が先・ファイル内容が後に結合される。
_Avoid_: プロンプト, prompt（OCR テンプレート用語との混同）

**Review Background File**:
Registered Repo の Repo OCR Overrides に属する、リポジトリルート相対の背景コンテキストファイルのパス。Global Settings には持たない（空＝未設定）。絶対パス、リポジトリ外へ出る相対パス、改行を含む値は設定として受け付けない。受け付ける値は正規化した相対パスとして保持する。シンボリックリンクは通常ファイルとみなさず使わない（最終成分および経路上の中間リンク経由でリポジトリ外へ出る場合を含む）。Review Worktree 上に通常ファイル（非 symlink）として存在し、解決後の実パスも Worktree 配下に収まるとき、Open Code Review の `--background-file` に渡す。OCR Requirement や Review Background を置き換えず、併存して渡す。パスは設定されているが欠落している、または通常ファイルでない（ディレクトリ・シンボリックリンク等）ときは `--background-file` を付けず Review Background のみで続行し、Review Manager プロセスログに警告を出す（Review Run の UI・PR コメント・ErrorMessage には載せない。それだけでは `failed` にしない）。通常ファイルを渡したあと OCR が内容を拒否した場合（空・サイズ上限・予約タグ等）は OCR 実行失敗として扱い、Review Run は `failed` になり得る。サーバー上の絶対パス指定や、ファイル内容の WebUI 編集は対象外。Open Code Review が `--background-file` 未対応の環境では、フラグ付与後の OCR 失敗として表面化し得る（実行前のバージョンゲートはしない）。
_Avoid_: background file（単独・曖昧）, 背景ファイルパス（曖昧）, REQUIREMENT.md（特定ファイル名に固定しない）

**OCR Requirement**:
Registered Repo の Repo OCR Overrides に属する、Administrator が書く追加コンテキスト文字列。空でなければ Review Background に結合される。Review Background File（リポジトリ内ファイル）とは別物で、排他ではない。
_Avoid_: requirement（単独・曖昧）, 背景テキスト（Review Background 全体との混同）

**PR Description Context**:
Review Background に含める Pull Request のタイトルと本文。コード diff とは別に LLM へ渡し、変更の意図をレビューに反映させる。本文が空の場合はタイトルのみ渡す。Registered Repo ごとの ON/OFF は設けず、Review Run では常に含める。本文は先頭から 8,000 ルーンで切り詰め、超過分は省略マーカーで示す。タイトルも本文も取得できない場合は PR Description Context ごと省略し、OCR Requirement のみでレビューを続行する。
_Avoid_: PR プロンプト, PR メタデータ（曖昧）

**OCR Review Output**:
Open Code Review CLI が `--format json` で返す構造化レビュー結果。`comments` 配列の各要素に `path`, `content`, `suggestion_code`, `existing_code`, `start_line`, `end_line`, `category`, `severity` を含む。スキーマと抽象化サンプルは [`docs/ocr-review-output.md`](docs/ocr-review-output.md) を参照。
_Avoid_: OCR JSON, レビュー結果（曖昧）

**OCR Review Summary**:
OCR Review Output の `summary` オブジェクト。1 回の OCR 実行について、レビューしたファイル数・指摘件数・トークン使用量・所要時間等の統計を含む。Review Run 詳細では次の既知フィールドを、値があるときだけ Administrator に示す: `files_reviewed`, `comments`, `total_tokens`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `elapsed`, `budget_exceeded`。数値フィールドは 3 桁カンマ区切りで表示する（UI Language とは独立）。`elapsed` は OCR の生文字列をそのまま表示する。`budget_exceeded` が true のときは、OCR Review Summary セクション内の統計テーブル直前に警告バナー（`.flash.error` 相当）で予算超過を示す。`false` またはキー欠落時はバナーも行も出さない。`tool_calls` は v1 では表示しない（生の OCR Review Output で確認可能）。表示位置は Review Run 詳細の OCR Review Output（生 JSON）の直前。UI 見出しは ja「OCR レビュー統計」/ en「OCR Review Summary」。`summary` が無い、または既知フィールドが一つも無い旧 OCR 出力ではセクションごと非表示とする。Review Manager は値を解釈・課金計算は行わず、パース時に未知フィールドは無視する。`summary` が無い・空・既知フィールドが一つも無い旧 OCR 出力ではセクション非表示とし、エラーにしない。OCR 出力 JSON のパースに失敗した場合も詳細ページは落とさず、OCR Review Summary は非表示のまま生の OCR Review Output を表示する。
_Avoid_: OCR JSON summary, レビューサマリー（曖昧）

**Comment Category**:
OCR Review Output の各指摘が属する分類ラベル（例: `maintainability`, `style`）。Review Manager は値を解釈・フィルタ・翻訳せず、OCR の生文字列を Review Comment Wrapper にパススルー表示する。
_Avoid_: カテゴリ（単独・曖昧）, 指摘種別（曖昧）

**Comment Severity**:
OCR Review Output の各指摘の深刻度ラベル（例: `low`, `medium`, `high`）。Review Manager は値を解釈・フィルタ・翻訳せず、OCR の生文字列を Review Comment Wrapper にパススルー表示する。Zero-Finding Review や Zero-Finding Approval の判定には使わない。
_Avoid_: 重要度（曖昧）, priority（OCR 用語との混同）

**Review Comment Wrapper**:
Review Manager が OCR 出力を Git Host に投稿する際に付与する Markdown の定型部分（見出し、指摘説明、Suggestion のコード表示、Warnings、件数サマリー、各指摘本文先頭の Comment Category / Comment Severity メタ行、および件数サマリー直後の Severity 内訳・Category 内訳の別リスト等）。件数サマリーと内訳は Review Comment Mode が inline / comment のどちらの場合も先頭に出す。GitHub インラインでは GitHub Suggestion Block を使い、それ以外では Fallback Code Fence と提案ラベルを使う。OCR 本文と同様に Review Language に合わせる。欠落した Category / Severity は表示せず、ある方だけ出す（表示前に前後空白を除き、空なら欠落）。各指摘本文先頭のメタ行は太字ラベル＋値＋中黒形式（severity を先）。ラベル語は Review Language に合わせ、Japanese / English / Chinese でそれぞれ「深刻度 / Severity / 严重程度」「分類 / Category / 分类」。値はパススルー（表示時のみ Markdown メタ文字をエスケープ）。片方だけならその側のみ。内訳は件数サマリー直後に Severity・Category を別行で出し（例: `**深刻度:** medium 2, low 1`）、その次元に値が一つも無ければ行ごと省略する。内訳は OCR 生文字列ごとの件数で、欠落分は内訳に含めない（総件数と内訳合計の不一致は許容）。内訳の並びは件数降順、同数なら文字列昇順とする。
_Avoid_: 投稿テンプレート, コメントヘッダー（曖昧）

**GitHub Suggestion Block**:
GitHub インライン review 専用の Markdown コードフェンス（`suggestion` タグ）で OCR の suggestion_code を包む表示形式。Pull Request 上で Apply ボタンを出す。existing_code は表示しない（diff 上の該当行が現状として見えるため）。投稿前に suggestion_code の先頭・末尾の改行のみ除去し、インデント（スペース・タブ）は保持する。
_Avoid_: suggestion 構文, コード提案（曖昧）

**Fallback Code Fence**:
GitHub インライン以外（Review Comment Mode が comment、インライン投稿失敗時のフォールバック、Gitea）で suggestion_code を表示する通常の Markdown コードフェンス。Registered Repo のファイル拡張子から言語タグを推定する。提案ラベル（**提案:** 等）を直前に付ける。
_Avoid_: 通常コードブロック, プレーンテキスト提案（曖昧）

**General Review Comment**:
行番号もファイルパスも持たない OCR 指摘。Pull Request 全体へのフィードバックを表し、Review Comment Wrapper では `(general)` 相当のラベルで見出す。
_Avoid_: 全体コメント, 総評（曖昧）

**Unresolved File Path Comment**:
行番号はあるが `path` が欠落した OCR 指摘。Review Comment Wrapper では `(general)` ではなく、Review Language ごとの「ファイル不明」ラベルで見出す。
_Avoid_: general コメント, パスなしコメント（曖昧）
**Review Language Scope**:
Review Language は Global Settings にデフォルトを持ち、Registered Repo の Repo OCR Overrides で上書きできる。UI Language は Global Settings のみで設定し、Repo ごとの上書きはしない。専用 UI で設定した Review Language は、レビュー実行時に組み立てる OCR config の language として注入する（移行期間中は旧 OCR Config JSON 内の language より常に優先）。
_Avoid_: 言語設定（曖昧）
_Avoid_: 言語設定（曖昧）

**Review Base Ref**:
`ocr review --from` に渡すマージ先参照。Pull Request の base branch を優先し、取得できない場合は Registered Repo に設定したデフォルトブランチを使う。
_Avoid_: ベースブランチ, ターゲットブランチ（曖昧）

**Review Run Retention**:
Review Run に紐づく OCR 出力ファイルを保持する日数。期限を過ぎたファイルは削除され、Review Run レコードはサマリー情報のみ残すか削除する。
_Avoid_: ログローテーション, データ保持（曖昧）

**Review Manager Process**:
Review Manager を構成する単一の Go プロセス。WebUI、PR ポーリング、Review Run スケジューリングを担い、OCR 実行は Open Code Review CLI を subprocess として起動する。
_Avoid_: サーバー, バックエンド（曖昧）

**Review Run Success**:
OCR 実行、レビュー結果の投稿、Zero-Finding Approval（有効時）、Post-Review Label Removal（有効時・除去条件を満たす場合）がすべて完了した Review Run の状態。このときのみ Pull Request Snapshot を更新し、Label 除去を行う（Post-Review Label Removal の除去条件は同項目を参照）。いずれかが失敗した場合は Review Run Success にならず、Post-Review Label Removal も実行しない。
_Avoid_: 完了, 成功（曖昧）

**Zero-Finding Review**:
OCR Review Output の `comments` 配列が空の Review Run。`warnings` や `message` の有無は指摘件数の判定に含めない。`status` が `failed` の総失敗は Zero-Finding Review ではない（PR に投稿せず Review Run は `failed`）。
_Avoid_: 指摘なしレビュー, クリーンレビュー（曖昧）

**Zero-Finding Summary Indicator**:
Zero-Finding Review の Review Comment Wrapper 先頭サマリー行に付ける記号。OCR の `warnings` が空で、かつ `message` が空または OCR のクリーン LGTM 定型文（`No comments generated. Looks good to me.`）のときだけ ✅（`message` が空なら 1 行目は Review Language のデフォルト文言、定型文ならその本文）。それ以外（劣化を示す `message`、または `warnings` が 1 件以上）なら ⚠（1 行目は `message` が非空ならその本文、空ならデフォルト文言。`warnings` が 1 件以上あればその下に `### Warnings` 見出しと箇条書きを続ける。`message` と `warnings` の両方があるときも同じ）。
_Avoid_: 成功マーク, チェックマーク（✅ が警告文と並ぶ誤認を招くため）

**Zero-Finding Approval**:
Zero-Finding Review でコメント投稿が成功したあと、Post-Review Label Removal の前に Review Manager が Git Host の Pull Request レビュー API で Approve を投稿する動作。Registered Repo ごとにオプトインでき、デフォルトは無効。GitHub の Registered Repo のみ対象とし、Gitea ではスキップする（コメント投稿まで成功すれば Review Run Success）。**Zero-Finding Summary Indicator が ✅ のときだけ** Approve する（不完全レビュー — `warnings` 非空、またはクリーン LGTM 定型文以外の非空 `message` — では Approve しない）。Review Comment Mode が inline のときは、サマリー付き PR レビュー 1 回の `event` を `APPROVE` にする（`COMMENT` との二重投稿はしない）。Review Comment Mode が comment のときは、先に `APPROVE` レビュー（Review Language の短い定型文）を投稿し、続けて Issue コメントでサマリーを投稿する（Approve 失敗時のリトライで Issue コメントが重複しないよう順序を固定）。inline で `APPROVE` 投稿が失敗したときは Issue コメントへフォールバックするが、Zero-Finding Approval 有効時はフォールバックでも先に `APPROVE` を試してから Issue コメントを投稿する。同一 Pull Request で Review Run が複数回成功した場合も同じルールを適用し、Zero-Finding のたびに Approve を投稿する。指摘が 1 件以上ある Review Run では `COMMENT` のみとし、過去の Approve を取り消す処理は行わない。Approve が失敗した場合は Review Run Success にならない。
_Avoid_: 自動承認, オートマージ（曖昧）

**Global Settings**:
Review Manager 全体に適用される運用設定。Poll Interval デフォルト、Review Concurrency 上限、Review Run Retention、デフォルトの Registered LLM Provider / Registered LLM Model、Global OCR Settings 等を含む。Registered Repo 設定で個別に上書きできる項目がある。
_Avoid_: システム設定（曖昧）

**Review Language**:
Open Code Review が Pull Request に投稿するレビューコメントの言語。UI Language とは独立に設定する。選択肢は Japanese / English / Chinese（OCR config の `language` に渡す値）。Global デフォルトは Japanese（`review_language`）。Registered Repo は `review_language` 列で上書きでき、空なら Global に従う。
_Avoid_: コメント言語, OCR 言語（曖昧）

**UI Language**:
Administrator が Review Manager WebUI で見る表示言語。選択肢は ja / en。デフォルトは ja。Global Settings（`ui_language`）のみで設定し、Registered Repo では上書きしない。
_Avoid_: 表示言語, ロケール（曖昧）

**Primary Action Button**:
Review Manager WebUI で設定の確定や新規リソース作成へ進むボタン。保存・Host 追加・Repo 追加に使う。色は青（`#2563eb`）。
_Avoid_: メインボタン, 送信ボタン（曖昧）

**Accent Action Button**:
Review Manager WebUI で副作用を伴う即時実行に使うボタン。手動 Review Run と LLM Connection Test が該当する。Primary Action Button（保存・追加）とは色を分け、緑（`#16a34a` 前後）を使う。
_Avoid_: 実行ボタン, アクションボタン（曖昧）

**Secondary Action Button**:
Review Manager WebUI で変更を破棄し、一覧や前画面へ戻るボタン。キャンセルに使う。色は灰（`#6b7280`）。
_Avoid_: 戻るボタン, リンクボタン（曖昧）

**Settings Toggle**:
Review Manager WebUI で永続的な有効/無効やオプションの on/off を表す二択コントロール。カード内の縦フォーム行ではラベル左・コントロール右。LLM Model のインライン編集行ではコンパクト配置（横並び）を例外として許す。状態の意味はフィールドラベルが担い、ノブ横に on/off 文言は置かない。ON 色は Primary Action Button と同じ青（`#2563eb`）。Registered Repo・Registered LLM Provider・Registered LLM Model の有効状態、Post-Review Label Removal、Zero-Finding Approval が該当する。
_Avoid_: スイッチ（曖昧）, トグルボタン, チェックボックス（一回限り操作との混同）

**Confirmation Checkbox**:
Review Manager WebUI で保存時に一度だけ行う破壊的操作の確認用チェック。行はコントロール左・ラベル右。Host PAT / Repo PAT / API キーのクリアが該当する。永続状態の on/off には使わない。
_Avoid_: クリアチェック, 削除チェック（曖昧）

**Git CLI Version**:
Review Manager Process の実行環境にインストールされた `git` コマンドのバージョン文字列（例: `git version 2.39.5`）。Repo Mirror の fetch や Review Worktree 作成に使うランタイム依存。Git Host（GitHub / Gitea）の API バージョンとは別。
_Avoid_: Git バージョン（Git Host と混同）, Git Host Version

**OCR CLI Version**:
Review Manager Process が subprocess で起動する Open Code Review CLI のバージョン。`ocr version` のセマンティックバージョンと短い Git commit（例: `1.0.9 (abc1234)`）を Administrator 向けに示す。platform や build date は含めない。
_Avoid_: OCR バージョン（曖昧）, Open Code Review バージョン（長い）

**Docker Image Tag**:
Review Manager の配布用コンテナイメージにビルド時に付与したタグ（例: `v1.2.3`, `sha-abc1234`, `local`）。CI では `ghcr.io/jo3qma/ocr-mng` に付くタグと対応する。レジストリ URL や digest は含めない。
_Avoid_: Docker バージョン, イメージバージョン（曖昧）

**Container Base Image**:
Review Manager のランタイム Docker イメージの `FROM` に使ったベース（現状 `debian:trixie-slim`）。About Page では 1 行のラベルに (1) Dockerfile の `FROM` タグと (2) コンテナ内 `/etc/os-release` から読んだ実 OS リリース（例: `Debian GNU/Linux 13 (trixie)`）を縦に 2 行で示す。golang ビルドステージは含めない。
_Avoid_: ベース OS（曖昧）, golang ビルドステージ

**About Page**:
Review Manager WebUI の読み取り専用ページ（`/about`）。Review Manager Version、Git CLI Version、OCR CLI Version、Docker Image Tag、Container Base Image を Administrator に示す。Global Settings の編集は行わない。ヘッダーナビ末尾（設定の後）から遷移する。UI Language が日本語のときナビ・ページタイトルは「バージョン情報」、英語のときは「About」。表示順は Review Manager Version → Docker Image Tag → Container Base Image → Git CLI Version → OCR CLI Version。各項目はラベルと値の 2 列テーブルで示す。
_Avoid_: システム情報（曖昧）, バージョンページ（Docker Image Tag 以外も含む正式名にしない）

**Review Manager Version**:
Review Manager Process（`rm` バイナリ）のビルド識別子。セマンティックバージョンと短い Git commit（例: `v1.2.3 (abc1234)`）。git タグが無いビルドは `dev (abc1234)` とする。ビルド時に ldflags で埋め込む。
_Avoid_: アプリバージョン（曖昧）, ocr-mng バージョン（実装名）

**Version Unavailable**:
About Page で実行時プローブ（Git CLI、OCR CLI、OS リリース等）が失敗したとき、またはビルド時埋め込み値が無いとき（Docker 外の `go run` 等での Docker Image Tag・Container Base Image の FROM 行）の表示。値の代わりに UI Language に合わせた固定文言（例: 日本語「取得できません」、英語「Unavailable」）を示す。エラー詳細は出さない。Container Base Image の OS リリース行はホスト／コンテナの `/etc/os-release` が読めれば表示する。
_Avoid_: N/A, エラーメッセージ表示
