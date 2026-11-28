# プロジェクト要件および自己評価チェックリスト

本プロジェクトで実装した成果物が、要求された要件をすべて満たしているかを自己評価するための要件リストです。
以下のチェックを実行し、スコアを算出します。

## 📋 要件チェックリスト

### 1. プロジェクト初期セットアップ
- [x] **R-1.1 モジュール名のカスタマイズ**: `go.mod` 内のモジュール名を自身のGitHubリポジトリ名に変更し、サポートするGoのバージョン（最新Go 1.27およびその直前1.26以上）が正しく指定されていること。
- [x] **R-1.2 GitHub Actions 権限設定**: `tagpr` や `goreleaser` が動作するように、GitHubリポジトリの `Settings > Actions > General > Workflow permissions` で 「Read and write permissions」が許可されていること。

### 2. 品質・セキュリティ基準
- [x] **R-2.1 セキュアロギング**: `slog` のマスキングおよび機密情報保護処理が実装されており、ログへの機密情報漏洩が防止されていること。
- [x] **R-2.2 静的解析のクリア**: `make lint` を実行し、すべての静的解析警告がないクリーンな状態であること。
- [x] **R-2.3 脆弱性診断のクリア**: `make vulncheck` を実行し、パッケージ脆弱性がないこと。
- [x] **R-2.4 テストとビルドの保証**: `make test` および `make build` が正常にパスすること。
- [x] **R-2.5 自動リリースの統合**: `.tagpr` および `.goreleaser.yaml`、各種GitHub Actionsワークフローが配置され、リリースフローが定義されていること。
- [x] **R-2.6 単体テスト(UT)の網羅**: 実装されたすべてのパッケージ・主要ロジックに対して、対応する単体テスト（UT）が作成されパスしていること。
- [x] **R-2.7 テスト品質の自動検証**: `TestMain` での goroutine リーク検出（`goleak`）および `golangci-lint` でのテスト品質監査（`paralleltest` / `testifylint` / `tparallel`）が設定され、テストコードの品質が担保されていること。
- [x] **R-2.8 ライセンス＆作成者ヘッダーの自動監査**: `make license-check` を通して Go ソースファイルのライセンス・作成者ヘッダーの欠落を自動検証でき、`make license-add` で自動付与できること。
- [x] **R-2.9 E2Eテストの実装**: VCSとGRS間のSIP/RTP対向通信を検証するエンドツーエンド（E2E）テストが実装されパスしていること。
- [x] **R-2.10 ED-137B/C 無線制御 FSM & PTT/Squelch**: 空中線通信状態（IDLE/TX/RX）の排他制御、PTT（送信要求）および Squelch（受話検出）イベントハンドリングが状態遷移機械（FSM）として実装・検証されていること。
- [x] **R-2.11 純粋 Go 実装による CGO-free / Zero-DB インメモリ設計**: 外部 DB や CGO ライブラリへの依存を一切排除し、標準ライブラリおよび Pure Go で SIP/RTP/PCM/WAV 処理を完結させていること。
- [x] **R-2.12 ED-137 SIP シグナリング & SDP ネゴシエーション**: `sipgo` および `pion/sdp` を用いて ED-137 無線/電話セッションの INVITE/200 OK/BYE ネゴシエーションとリアルタイムセッション管理が実装されていること。
- [x] **R-2.13 RTP パケット解析 & ED-137 ヘッダー拡張 (Header Extension)**: `pion/rtp` を用いた G.711 μ-law 音声のパケット送受信、および ED-137 仕様に基づく PTT/Squelch/RSSI ヘッダー拡張のエンコード/デコードが実装されていること。
- [x] **R-2.14 セキュアロギング & インメモリリングバッファ監視**: 通信・PTT・SIPイベントを構造化ログ（`slog`）で記録し、Webコンソール向けに最新300件のインメモリリングバッファでリアルタイム可視化できること。
- [x] **R-2.15 リアルタイム可観測性 & ジッタバッファ監視**: 動的適応型ジッタバッファ（20〜200ms）の遅延・パケットロス・音声スペクトラム解析（Web Audio API）によるリアルタイム品質監視が整備されていること。
- [x] **R-2.16 PCAP パケット解析 & 音声デコード抽出**: PCAP キャプチャファイルから SIP/RTP パケットを抽出し、G.711 μ-law 音声をデコードして WAV ファイルを復元する機能が実装されていること。

### 3. 高度な運用・可観測性・UI機能 (Musubi ナレッジ統合)
- [x] **R-3.1 スタンドアロン VCS HTMX Web コンソール**: `//go:embed` によるローカルアセット内包、HTMX によるリアルタイム周波数切替、PTT/スケルチ状態表示、電話発着信、音声可視化コンポーネントが実装されていること。
- [x] **R-3.2 GRS エミュレータ & 音声ループバック**: 擬似パイロット/無線機として動作する GRS エミュレータが提供され、エコーバック、テストトーン（1kHz）、パイロット合成音声の再生機能が整備されていること。
- [x] **R-3.3 録音クォータ管理 & WAV キャッシュ**: 最大録音件数（デフォルト100件）および最大録音時間（デフォルト5分）の上限管理、およびストレージ容量クォータ超過時の自動ローテーションが実装されていること。
- [x] **R-3.4 通信相手死活監視 (Supervision)**: 接続先 GRS および SIP ピアのハートビート・接続状態をインメモリマップで追跡し、切断時の自動再試行および UI での即時アラート表示が実装されていること。
- [x] **R-3.5 多層 E2E テストフレームワーク**: `make test`（単体/カバレッジ 80% 以上）、`make aerovoice-test`（ED-137 プロトコル検証）、`make vcs-frontend-e2e`（Headless Chrome による VCS HTMX UI 検証）の多層テストが整備されていること。
- [x] **R-3.6 クロスコンパイル & ポータブル配布**: CGO_ENABLED=0 による Windows/macOS（Intel/ARM）クロスコンパイル（`make build-cross`）が整備され、単一バイナリでどこでも即座に実行可能であること。
- [x] **R-3.7 AI カスタムスキル体系の整備 (Claude & Antigravity 両対応)**: 26種類の専門スキルが `.claude/skills/` および `.agents/skills/` に配備され、`make check` により構文検証をパスすること。
- [x] **R-3.8 リリース管理＆Go バージョン SSOT**: `go-version-file: 'go.mod'` により Go バージョンを `go.mod` に一元管理し、`internal/version/version.go` から GoReleaser v2 `-ldflags` によるメタデータ埋め込みが実装されていること。
- [x] **R-3.9 ジッタバッファ実再生＆完全オフライン HTMX 内包**: RTP 受信経路に `JitterBuffer` プレイアウト・ループが接続され、`htmx.min.js` が `//go:embed` でバイナリ完全内包されていること。
- [x] **R-3.10 ED-137C 相互接続拡張（SDP/R2S/PTT調停/カップリング/Failover/BSS/着信応答）**: ED-137C 準拠 SDP・`WG67-Version`・R2S Keepalive・PTT 優先調停・Stuck-Mic 保護・周波数カップリング・Main/Standby フェイルオーバー・BSS 最良信号選択・VCS 電話着信応答が実装・検証されていること。
- [x] **R-3.11 PCAPNG/Loopback/LiveCapture・Vol.4 メタデータ/SIPREC・CLI 適合試験・Prometheus/Security**: PCAPNG/Loopback 解析・ライブ PCAP 収録、JSON サイドカー＋SIPREC (RFC 7866)、`aerovoice-check` CLI（JUnit/JSON 出力）、`/metrics`・ループバック限定 `goroutineleak` pprof・認証/Origin/SIPS/SRTP セキュリティ制御が整備されていること。

---

## 📈 自己評価結果

- **合計要件数**: 29
- **達成要件数**: 29 / 29
- **適合率 (達成数/29)**: 100.00 %
