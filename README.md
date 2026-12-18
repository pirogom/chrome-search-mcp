# Chrome Search MCP (for Claude Code + oMLX / Local LLMs)

> **Language:** **한국어** | [English](README.en.md)

**Chrome Search MCP**는 로컬 LLM(oMLX 등)을 연결한 **Claude Code** 환경에서 실제 크롬 브라우저를 통해 웹 검색(`web_search`)과 웹 페이지 본문 추출(`web_fetch`)을 수행할 수 있도록 해주는 **Go 기반 MCP 서버 (`Streamable HTTP` / `SSE` / `stdio`)**와 **Manifest V3 크롬 익스텐션**입니다.

## 권장 아키텍처 (서버 Mac + 클라이언트 PC 분리 구성)

oMLX가 실행되는 **맥(서버)**과 Claude Code를 실행하는 **작업 PC(클라이언트)**가 분리된 환경에서 **MCP는 oMLX가 아니라 Claude Code에 직접 연결**하는 것이 정석입니다.

```text
[작업 PC: Claude Code]  ──(LLM 추론만: /v1/messages)──────────> [Mac: oMLX (MCP 비활성화)]
         │
         └──(Streamable HTTP: http://<MAC_IP>:18766/mcp)──────> [Mac: chrome-search-mcp 데몬]
                                                                          │ (WS 127.0.0.1:18765)
                                                                          ▼
                                                                [Mac: 격리된 Chrome + 익스텐션]
```

> **왜 oMLX가 아니라 Claude Code에 연결해야 하나요?**
> - oMLX의 `mcp.json`에 MCP를 켜둔 채 Claude Code를 붙이면, oMLX가 `/v1/messages` 요청에 `chrome-search__*` 도구를 자동 주입하지만 서버에서 실행하지 않고 그대로 Claude Code로 넘겨 `No such tool available` 에러가 발생합니다.
> - **oMLX는 순수 LLM 추론 서버로만 두고(MCP 끔)**, Claude Code가 `chrome-search-mcp`에 직접 접속해 도구를 실행하도록 분리하면 충돌 없이 안정적으로 동작합니다.
> - 공식 Claude를 쓸 때는 `claude`를 그대로 쓰고, 로컬 LLM을 쓸 때만 `--mcp-config` + `--disallowedTools "WebSearch,WebFetch"`로 실행하면 공식 환경과 로컬 환경이 완전히 분리됩니다.

---

## 주요 특징

- **단일 Go 바이너리 (HTTP/SSE 데몬 + `stdio` 겸용)**: `--http-addr 0.0.0.0:18766`을 지정하면 원격 PC에서 접속 가능한 Streamable HTTP(`/mcp`)·SSE(`/sse`) 데몬으로 동작하며, 옵션을 생략하면 기존 `stdio` 모드로 동작합니다.
- **LAN 접근 보호 (Bearer Token)**: `--http-token` / `CHROME_MCP_HTTP_TOKEN`으로 `/mcp`·`/sse` 엔드포인트에 `Authorization: Bearer <token>` 인증을 적용할 수 있습니다.
- **로컬 LLM 최적화 출력**: Readability 본문 추출 + HTML-to-Markdown 변환 + 불필요한 이미지/링크 정리 + `max_chars` UTF-8 안전 절단으로 작은 컨텍스트 윈도우를 효율적으로 사용합니다.
- **실제 브라우저 렌더링**: JS/SPA 페이지를 크롬 백그라운드 탭에서 렌더링한 뒤 DOM을 추출하고 즉시 탭을 닫아 누수를 방지합니다.
- **완벽한 프로필 격리**: `--user-data-dir`을 사용하는 OS별 실행 스크립트를 제공하여 평소 사용하는 크롬의 로그인 세션·쿠키·히스토리와 절대 섞이지 않습니다.

---

## 제공 MCP 도구

| 도구 | 설명 | 주요 파라미터 |
| --- | --- | --- |
| `web_search` | 검색 엔진으로 웹 검색 후 제목·URL·스니펫 목록 반환 | `query` (필수), `engine` (`duckduckgo` 기본 / `google` / `bing`), `max_results` (1~10, 기본 5) |
| `web_fetch` | 지정한 HTTP/HTTPS URL을 열어 정제된 Markdown 본문 반환 | `url` (필수), `max_chars` (기본 12000), `wait_ms` (기본 1000), `include_links` (기본 `false`) |
| `browser_status` | 크롬 익스텐션 연결 상태 및 브릿지 정보 확인 | 없음 |

---

## 1. MCP 서버 빌드

Go 1.24+가 설치된 환경에서 빌드합니다:

```bash
# 현재 OS용 빌드
CGO_ENABLED=0 go build -o dist/chrome-search-mcp ./cmd/chrome-search-mcp

# macOS (Apple Silicon) 크로스 컴파일 (Windows/Linux에서 Mac용 빌드)
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/chrome-search-mcp-darwin-arm64 ./cmd/chrome-search-mcp

# Windows PowerShell에서 Mac(Apple Silicon)용 크로스 컴파일
$env:CGO_ENABLED="0"; $env:GOOS="darwin"; $env:GOARCH="arm64"; go build -o dist\chrome-search-mcp-darwin-arm64 .\cmd\chrome-search-mcp
```

---

## 2. 서버 PC (Mac) 설정

### 2-1. oMLX에서 `chrome-search` MCP 비활성화
- oMLX는 순수 LLM 추론 서버(`/v1/messages`)로만 사용합니다.
- 기존에 oMLX의 `mcp.json`에 `chrome-search`를 넣어두셨다면 `"enabled": false`로 바꾸거나 제거한 뒤 oMLX를 재시작하세요.
- oMLX가 LAN에서 접속 가능하도록 바인딩(`0.0.0.0:8000` 등)되어 있는지 확인합니다.

### 2-2. 격리된 크롬 실행 (Mac)
```bash
chmod +x scripts/launch-chrome-macos.sh
./scripts/launch-chrome-macos.sh
```
- 기본 프로필 경로: `~/.chrome-search-mcp-profile`

> **Chrome 137+ 참고사항**
> 최신 정식 Google Chrome에서는 보안 정책상 `--load-extension` 플래그가 무시될 수 있습니다(Chromium / Chrome for Testing에서는 자동 로드됨).
> 익스텐션이 자동으로 보이지 않는 경우, **격리된 크롬 창에서 최초 1회만**:
> 1. 주소창에 `chrome://extensions` 입력
> 2. 우측 상단 **개발자 모드(Developer mode)** 활성화
> 3. **압축해제된 확장 프로그램을 로드합니다(Load unpacked)** 클릭 후 이 저장소의 `extension/` 폴더 선택
>
> 한 번 로드하면 해당 `--user-data-dir` 프로필에 영구적으로 유지됩니다.

### 2-3. `chrome-search-mcp` HTTP/SSE 데몬 실행 (Mac)
[scripts/start-mcp-server-macos.sh](scripts/start-mcp-server-macos.sh)를 사용해 LAN에서 접속 가능한 HTTP MCP 서버를 실행합니다:

```bash
chmod +x scripts/start-mcp-server-macos.sh

# LAN 보호용 토큰 지정 권장
CHROME_MCP_HTTP_TOKEN="my-secret-token" ./scripts/start-mcp-server-macos.sh
```

실행되면 아래와 같이 엔드포인트가 출력됩니다:
- `MCP Endpoint`: `http://<MAC_IP>:18766/mcp` (Claude Code용 Streamable HTTP)
- `SSE Endpoint`: `http://<MAC_IP>:18766/sse` (레거시 SSE 클라이언트 호환용)
- `Health Check`: `http://<MAC_IP>:18766/health`

> **macOS 방화벽 참고:** macOS 방화벽이 켜져 있다면 최초 실행 시 "들어오는 네트워크 연결 허용" 팝업에서 **허용**을 누르세요.

---

## 3. 클라이언트 PC (Claude Code) 설정

작업 PC에서 먼저 Mac의 헬스 체크가 응답하는지 확인합니다:

```bash
curl http://<MAC_IP>:18766/health
```
`"connected": true`가 나오면 크롬 익스텐션까지 정상 연결된 상태입니다.

### 방법 A: 제공 스크립트로 바로 실행 (추천 — 공식 `claude`와 완전 분리)

로컬 LLM을 쓸 때만 `chrome-search-mcp`를 붙이고 내장 `WebSearch`/`WebFetch`를 숨깁니다. 평소 공식 `claude` 명령에는 전혀 영향을 주지 않습니다.

#### Windows (PowerShell) — [scripts/claude-local-windows.ps1](scripts/claude-local-windows.ps1)
```powershell
.\scripts\claude-local-windows.ps1 -MacHost "192.168.0.50" -HttpToken "my-secret-token"

# 모델 지정 및 추가 인자 전달 예시
.\scripts\claude-local-windows.ps1 -MacHost "192.168.0.50" -HttpToken "my-secret-token" -Model "qwen3-coder"
```
PowerShell 프로필(`$PROFILE`)에 함수를 등록해두면 어디서든 `claude-local`로 실행할 수 있습니다:
```powershell
function claude-local {
    & "C:\path\to\chrome-search-mcp\scripts\claude-local-windows.ps1" `
        -MacHost "192.168.0.50" `
        -HttpToken "my-secret-token" @args
}
```

#### macOS / Linux — [scripts/claude-local-macos-linux.sh](scripts/claude-local-macos-linux.sh)
```bash
chmod +x scripts/claude-local-macos-linux.sh
OMLX_MAC_HOST="192.168.0.50" CHROME_MCP_HTTP_TOKEN="my-secret-token" ./scripts/claude-local-macos-linux.sh
```
`~/.zshrc` 또는 `~/.bashrc` 별칭 예시:
```bash
alias claude-local='OMLX_MAC_HOST="192.168.0.50" CHROME_MCP_HTTP_TOKEN="my-secret-token" /path/to/chrome-search-mcp/scripts/claude-local-macos-linux.sh'
```

### 방법 B: 설정 파일(`claude-mcp.example.json`)을 직접 `--mcp-config`로 지정

[claude-mcp.example.json](claude-mcp.example.json)을 복사해 `~/.claude/omlx-mcp.json`으로 저장하고 `YOUR_MAC_IP`와 `YOUR_SECRET_TOKEN`을 수정합니다:

```json
{
  "mcpServers": {
    "chrome-search": {
      "type": "http",
      "url": "http://192.168.0.50:18766/mcp",
      "headers": {
        "Authorization": "Bearer my-secret-token"
      }
    }
  }
}
```

그다음 아래처럼 실행합니다:
```bash
ANTHROPIC_BASE_URL="http://192.168.0.50:8000" \
ANTHROPIC_API_KEY="omlx-local" \
claude --mcp-config ~/.claude/omlx-mcp.json --disallowedTools "WebSearch,WebFetch"
```

### (선택) 매번 승인 팝업 없이 자동 허용하기
클라이언트 PC의 `~/.claude/settings.json`에 아래 권한을 추가하면 `chrome-search` 도구 호출 시 매번 확인을 누르지 않아도 됩니다:

```json
{
  "permissions": {
    "allow": [
      "mcp__chrome-search__web_search",
      "mcp__chrome-search__web_fetch",
      "mcp__chrome-search__browser_status"
    ]
  }
}
```

> **동작 확인:** Claude Code 세션 안에서 `/mcp`를 입력했을 때 `chrome-search`가 `connected` 상태이고 도구 3개(`web_search`, `web_fetch`, `browser_status`)가 보이면 완료입니다.

---

## (참고) 로컬 `stdio` 모드

원격 HTTP 데몬 대신 로컬 단일 프로세스(`stdio`)로 실행하려면 `--http-addr` 옵션을 생략하면 기본 `stdio` 모드로 실행됩니다.

단, **Claude Code를 oMLX에 붙여 쓸 때는 oMLX 쪽 `chrome-search` MCP를 반드시 비활성화**해야 합니다.

---

## CLI 옵션 및 보안

- `--http-addr` / `CHROME_MCP_HTTP_ADDR`: 설정 시 HTTP/SSE MCP 데몬 모드로 실행 (예: `0.0.0.0:18766`, 미설정 시 `stdio` 모드)
- `--http-token` / `CHROME_MCP_HTTP_TOKEN`: HTTP/SSE 엔드포인트(`/mcp`, `/sse`)용 선택적 Bearer 인증 토큰 (`Authorization: Bearer <token>`, LAN 노출 시 설정 권장)
- `--ws-addr` / `CHROME_MCP_WS_ADDR`: 크롬 익스텐션용 WebSocket 브릿지 바인딩 주소 (기본값: `127.0.0.1:18765`, 로컬호스트 전용 권장)
- `--token` / `CHROME_MCP_TOKEN`: 크롬 익스텐션 WebSocket용 선택적 공유 인증 토큰 (설정 시 익스텐션 팝업의 `Auth Token`에도 동일 값 입력)
- `--max-concurrency`: 동시 처리 가능한 최대 탭 수 (기본값: `3`)
- `--default-timeout`: 동시성 슬롯 획득 후 실제 브라우저 실행 타임아웃 (기본값: `30s`)
- `--queue-timeout`: 병렬 요청이 동시성 큐에서 대기할 수 있는 최대 시간 (기본값: `120s`)
- `--search-interval`: 직렬화된 `web_search` 요청 간 최소 간격 (기본값: `1s`, 검색 엔진 봇 차단 방지)
- `--cache-ttl`: 동일 URL/검색어 단기 결과 캐시 유지 시간 (기본값: `60s`, `0`으로 비활성화, 동시 중복 요청은 `singleflight`로 자동 병합)

## 테스트

```bash
go test -v ./...
```
