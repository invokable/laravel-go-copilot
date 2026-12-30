# AGENTS.md

Laravel for Go 向けに、公式Copilot SDK（microsoft/copilot-sdk Go版）を基盤としてGitHub CopilotをAIテキストプロバイダーとして登録するパッケージです。Rust版（laravel-rust-copilot想定）より先にGo版を作っており、**Go版が完成形の正**です。設計判断・エラー変換・環境変数名は、将来のRust版がこのリポジトリに合わせます。

## まず読むもの

- スキル: [.agents/skills/developing-laravel-go-packages/SKILL.md](.agents/skills/developing-laravel-go-packages/SKILL.md)。フレームワークAPIを使う前に必ず読み、案内に従って同梱ドキュメント（依存バージョンと一致する公式ガイド一式）を探すこと。依存パッケージのソースコードを直接読むのは、ドキュメントで確認できない場合の最後の手段とする。
- 主に読むガイド: 同梱ドキュメントの `ai.md`（あわせて `packages.md`、`configuration.md`、`testing.md`）。プロバイダーの仕組み、モデルティア、ツール、ストリーミングはここが正。型の詳細は同梱ドキュメントで確認できない場合のみ `go.laravel.com/ai` パッケージ（provider.go / message.go / tool.go / errors.go）を読む。日本語版は https://kawax.biz/jp/go/ai 。食い違ったら同梱版が正。
- 公式Copilot SDK: https://github.com/microsoft/copilot-sdk （Go版は `go/`、バージョンは go.mod でピン）。bundler・接続方式・認証の仕様はSDKのREADMEが正です。
- 既存コード: `copilot.go`（登録・環境変数）、`provider.go`（ai.TextProvider実装）、`classify.go`（ai.ClassificationProvider実装、decisions.ask変換）、`session.go`（SDKラッパー、内部interface `runner`）、`convert.go`（履歴・ツール変換）、`errors.go`（エラー変換）。

## 設計の前提（変える場合は理由をPR本文に書く）

- 1ステップ＝使い捨てセッション。Laravel側ループが履歴を毎回渡す前提に合わせ、セッションに状態を持たせない。
- ツールは `IsTerminal: true` ＋捕捉のみのハンドラで登録し、実行・承認はLaravel側ループに一本化する。セッション内でツールを実行しない。
- セッションは `ModeEmpty` ＋カスタムツールのみ（`AvailableTools` 制限）。組み込みツールをモデルに公開しない。
- 接続方式の既定は `stdio`（子プロセス、クラッシュ隔離あり）。`inprocess` は選択肢として残す。
- Classification（decisions.ask）は同じプロバイダー型に実装済みで、1回の登録でテキストと分類の両方に使える。添付非対応・refused除外はPHP版（laravel-copilot-sdk）に揃える。
- 公式SDKへの依存が本体なので、既存パッケージの「新しい外部依存は原則追加しない」の例外。SDKのバージョン追随は明示的に上げる。

## 環境変数

- 接頭辞は `COPILOT_`（例: `COPILOT_GITHUB_TOKEN`、`COPILOT_MODEL`、`COPILOT_CONNECTION`）。`app.Env()` から読み、コードのOptionが優先。
- READMEの表と揃えること。認証情報の値をログ・テスト・PR本文に出さない。

## テスト

`go.mod` のGoバージョンで、CIと同じコマンドを通すこと:

```shell
gofmt -l .   # 出力が空であること
go vet ./...
go test ./...
```

単体テストは内部interface `runner` のfakeで書き、CIでクレジットを消費しない。実Copilot接続テストは `integration` ビルドタグで分離し、手動実行のみ（最安モデル、短いプロンプト）。実行前にクレジット消費の確認を取ること。

## ルール

- 変更はこのリポジトリ内のみ。
- バージョンタグを打たない。リリースは別途確認してから行う。
- 直接mainへpushせず、PRを作成して確認を取る（初回pushを除く）。
