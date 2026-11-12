package node

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// v2PendingAllowance says why one desktop screen may still call a method that is not built for
// protocol 2 (it answers ErrV2NotBuilt, or a zero value as GetSharingStatus and GetExitPayment do).
// Every allowance names the desktop file with the call site, the kind of the reason, and a case of
// the frontend test that proves it:
//
//   - "метод скрыт: …" — the control is behind a protocol check, so on protocol 2 it is hidden or
//     disabled and the action does not run; the case shows that;
//   - "путь v1: …" — the whole screen is not mounted on protocol 2; the case shows that;
//   - "БЛОК: …" — the screen is mounted on protocol 2 and its file is outside this branch: the case
//     shows the call site is reachable, and the report carries the block.
//
// The guard fails on a pending call site without an allowance and on an allowance that has no call
// site, no pending method or no proof. A "метод скрыт" claim is not taken on trust: the named
// frontend case has to assert the inactivity itself.
type v2PendingAllowance struct {
	Method string // NodeApi method
	File   string // desktop source, relative to frontend/src
	Why    string // starts with "метод скрыт", "путь v1" or "БЛОК"
	Test   string // frontend test file, relative to frontend/test
	Case   string // test case title; it must name the method
}

const (
	v2PendingHidden = "метод скрыт"
	v2PendingV1     = "путь v1"
	v2PendingBlock  = "БЛОК"
)

var v2PendingCallsAllowed = []v2PendingAllowance{
	// The VPN screen is shared by both protocols: on protocol 2 its v1-only actions do nothing, and
	// their controls are hidden or disabled with a title.
	{
		Method: "StartSharing", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: раздача на v2 не собрана; действие не запускается, кнопка неактивна с подсказкой",
		Test: "v2-gating.test.mjs", Case: "protocol 2: StartSharing is not called from the share action",
	},
	{
		Method: "StopSharing", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: остановка раздачи на v2 не собрана; действие не запускается",
		Test: "v2-gating.test.mjs", Case: "protocol 2: StopSharing is not called from the share action",
	},
	{
		Method: "MeasureUploadCapacity", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: измерение скорости для раздачи не запускается на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: MeasureUploadCapacity is not called from the share action",
	},
	{
		Method: "SetVPNAutoSwitch", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: переключатель автопереключения не рисуется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SetVPNAutoSwitch is not called from the auto-switch control",
	},
	{
		Method: "SetExitFreePeers", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: список бесплатных собеседников выхода не рисуется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SetExitFreePeers is not called from the free peers list",
	},
	{
		Method: "ProbeExitNode", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: кнопка «Проверить» у выхода не рисуется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: ProbeExitNode is not called from the exit test button",
	},
	{
		Method: "PayExit", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: блок оплаты выхода не рисуется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: PayExit, SetPayAsset and SetAutoPay stay behind the pay block",
	},
	{
		Method: "SetPayAsset", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: выбор средства оплаты не рисуется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: PayExit, SetPayAsset and SetAutoPay stay behind the pay block",
	},
	{
		Method: "SetAutoPay", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: автоплата выхода не рисуется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: PayExit, SetPayAsset and SetAutoPay stay behind the pay block",
	},
	{
		Method: "GetSharingStatus", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: состояние раздачи v1 не спрашивается в refresh на protocol 2 (нули не рисуются как рынок)",
		Test: "v2-gating.test.mjs", Case: "protocol 2: GetSharingStatus is not asked in refresh",
	},
	{
		Method: "GetExitPayment", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: состояние оплаты выхода v1 не спрашивается на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: GetExitPayment is not asked in refreshPay",
	},
	{
		Method: "RefreshExitNodes", File: "lib/views/Proxy.svelte",
		Why:  "метод скрыт: поиск выходов v1 не запускается в loadExits, когда протокол 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: RefreshExitNodes is not called from the exit scan",
	},
	// Calls: the v1-only controls of the call path and the guard card are shut until the core is
	// known to be protocol 1; an unanswered read is not taken for version 1.
	{
		Method: "SetGuardMode", File: "lib/components/GuardCard.svelte",
		Why:  "метод скрыт: карточка защиты неактивна, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SetGuardMode, PinGuard and UnpinGuard stay inactive",
	},
	{
		Method: "PinGuard", File: "lib/components/GuardCard.svelte",
		Why:  "метод скрыт: закрепление стража неактивно, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SetGuardMode, PinGuard and UnpinGuard stay inactive",
	},
	{
		Method: "UnpinGuard", File: "lib/components/GuardCard.svelte",
		Why:  "метод скрыт: открепление стража неактивно, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SetGuardMode, PinGuard and UnpinGuard stay inactive",
	},
	{
		Method: "MeasureUploadCapacity", File: "lib/components/call/CallControls.svelte",
		Why:  "метод скрыт: измерение исходящей скорости в звонках неактивно, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: MeasureUploadCapacity is not called from the call controls",
	},
	{
		Method: "GetCallPath", File: "lib/components/call/CallPathBadge.svelte",
		Why:  "метод скрыт: значок пути не рисуется, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: GetCallPath is not asked",
	},
	{
		Method: "GetCallRelays", File: "lib/components/call/CallPathPanel.svelte",
		Why:  "метод скрыт: панель пути показывает нейтральный текст, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: GetCallRelays, SwitchCallRelay and AddRelay are not called from the path panel",
	},
	{
		Method: "SwitchCallRelay", File: "lib/components/call/CallPathPanel.svelte",
		Why:  "метод скрыт: смена релея в панели пути недоступна, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: GetCallRelays, SwitchCallRelay and AddRelay are not called from the path panel",
	},
	{
		Method: "AddRelay", File: "lib/components/call/CallPathPanel.svelte",
		Why:  "метод скрыт: добавление релея из панели пути недоступно, пока протокол не известен как 1",
		Test: "v2-gating.test.mjs", Case: "protocol 2: GetCallRelays, SwitchCallRelay and AddRelay are not called from the path panel",
	},
	// The v1 network screens are not mounted on protocol 2 at all.
	{
		Method: "GetRelayStatus", File: "lib/components/RelayCard.svelte",
		Why:  "путь v1: карточка релея v1 не монтируется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: RelayCard is not mounted, so GetRelayStatus, SetRelaySettings and AddRelay are not called",
	},
	{
		Method: "SetRelaySettings", File: "lib/components/RelayCard.svelte",
		Why:  "путь v1: настройки релея v1 не монтируются на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: RelayCard is not mounted, so GetRelayStatus, SetRelaySettings and AddRelay are not called",
	},
	{
		Method: "AddRelay", File: "lib/components/RelayCard.svelte",
		Why:  "путь v1: добавление релея из карточки v1 не монтируется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: RelayCard is not mounted, so GetRelayStatus, SetRelaySettings and AddRelay are not called",
	},
	{
		Method: "CheckSites", File: "lib/components/SiteCheck.svelte",
		Why:  "путь v1: окно проверки сайтов v1 не монтируется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SiteCheck is not mounted, so CheckSites, GetSiteLists, GetProbeDomains, SetProbeDomains and SetCustomSites are not called",
	},
	{
		Method: "GetSiteLists", File: "lib/components/SiteCheck.svelte",
		Why:  "путь v1: списки сайтов выхода v1 не монтируются на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SiteCheck is not mounted, so CheckSites, GetSiteLists, GetProbeDomains, SetProbeDomains and SetCustomSites are not called",
	},
	{
		Method: "GetProbeDomains", File: "lib/components/SiteCheck.svelte",
		Why:  "путь v1: домены проверки выхода v1 не монтируются на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SiteCheck is not mounted, so CheckSites, GetSiteLists, GetProbeDomains, SetProbeDomains and SetCustomSites are not called",
	},
	{
		Method: "SetProbeDomains", File: "lib/components/SiteCheck.svelte",
		Why:  "путь v1: настройка доменов проверки v1 не монтируется на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SiteCheck is not mounted, so CheckSites, GetSiteLists, GetProbeDomains, SetProbeDomains and SetCustomSites are not called",
	},
	{
		Method: "SetCustomSites", File: "lib/components/SiteCheck.svelte",
		Why:  "путь v1: свои сайты выхода v1 не монтируются на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: SiteCheck is not mounted, so CheckSites, GetSiteLists, GetProbeDomains, SetProbeDomains and SetCustomSites are not called",
	},
	// The chat's request bar is v1; its blocked branch belongs to both protocols and stays.
	{
		Method: "AcceptMessageRequest", File: "lib/stores/chats.js",
		Why:  "метод скрыт: кнопки запроса на переписку не монтируются на protocol 2 (RequestBar через Conversation)",
		Test: "v2-gating.test.mjs", Case: "protocol 2: AcceptMessageRequest and DismissMessageRequest are not reachable from the chat",
	},
	{
		Method: "DismissMessageRequest", File: "lib/stores/chats.js",
		Why:  "метод скрыт: отклонение запроса на переписку недоступно на protocol 2",
		Test: "v2-gating.test.mjs", Case: "protocol 2: AcceptMessageRequest and DismissMessageRequest are not reachable from the chat",
	},
	// A recorded block: the link dialog is mounted on both protocols and still offers AddRelay. Its
	// file is outside this branch (order №490), so the case proves the gap instead of hiding it.
	{
		Method: "AddRelay", File: "lib/components/OpenLink.svelte",
		Why:  "БЛОК: окно ссылок работает на обоих протоколах и предлагает добавить релей; файл вне владения №490",
		Test: "v2-gating.test.mjs", Case: "protocol 2: the link dialog still offers AddRelay (known block)",
	},
}

var appCallRe = regexp.MustCompile(`\bApp\.([A-Za-z0-9_]+)\(`)

// TestV2PendingBackendIsNotBehindDesktopButtons is the guard for CALLS-DESKTOP-1: an interface
// action must not run into "v2 is not built". It takes the methods v2PendingBackend answers and no
// protocol 2 backend overrides, takes every App.<Method>( call in the desktop sources by file, and
// fails when a call site is not allowed with a proven reason.
func TestV2PendingBackendIsNotBehindDesktopButtons(t *testing.T) {
	pendingAll := v2PendingMethods(t)
	implemented := v2ImplementingMethods(t)
	pending := make(map[string]bool, len(pendingAll))
	for name := range pendingAll {
		if !implemented[name] {
			pending[name] = true
		}
	}
	if len(pending) == 0 {
		t.Fatal("no pending methods found: the guard would pass for the wrong reason")
	}

	calls := desktopAppCalls(t)
	frontend := desktopFrontend(t)

	allowed := make(map[string]v2PendingAllowance, len(v2PendingCallsAllowed))
	var bad, stale []string
	for _, a := range v2PendingCallsAllowed {
		key := a.Method + "\x00" + a.File
		if _, dup := allowed[key]; dup {
			stale = append(stale, a.Method+" in "+a.File+" (duplicate allowance)")
			continue
		}
		allowed[key] = a
	}
	for method, files := range calls {
		if !pending[method] {
			continue
		}
		for file, lines := range files {
			if _, ok := allowed[method+"\x00"+file]; ok {
				continue
			}
			bad = append(bad, method+" — "+file+":"+strings.Join(lines, ", "))
		}
	}
	for _, a := range v2PendingCallsAllowed {
		switch {
		case !pendingAll[a.Method]:
			stale = append(stale, a.Method+" in "+a.File+" (no longer pending)")
			continue
		case len(calls[a.Method][a.File]) == 0:
			stale = append(stale, a.Method+" in "+a.File+" (no call site)")
			continue
		}
		if problem := v2ProofProblem(frontend, a); problem != "" {
			stale = append(stale, a.Method+" in "+a.File+": "+problem)
		}
	}
	sort.Strings(bad)
	sort.Strings(stale)
	if len(bad) == 0 && len(stale) == 0 {
		return
	}

	var b strings.Builder
	if len(bad) > 0 {
		b.WriteString("these v2 methods are not built but the desktop calls them:\n")
		for _, line := range bad {
			b.WriteString("  " + line + "\n")
		}
		b.WriteString("hide or disable the control on protocol 2, or allow the call site with a proven reason\n")
	}
	if len(stale) > 0 {
		b.WriteString("these v2PendingCallsAllowed entries are stale or unproven and must go:\n")
		for _, line := range stale {
			b.WriteString("  " + line + "\n")
		}
	}
	t.Fatal(b.String())
}

// v2ProofProblem checks that the named frontend case exists and really proves the claim.
func v2ProofProblem(frontend string, a v2PendingAllowance) string {
	switch {
	case strings.HasPrefix(a.Why, v2PendingHidden), strings.HasPrefix(a.Why, v2PendingV1), strings.HasPrefix(a.Why, v2PendingBlock):
	default:
		return "reason must start with «" + v2PendingHidden + "», «" + v2PendingV1 + "» or «" + v2PendingBlock + "»"
	}
	if a.Test == "" || a.Case == "" {
		return "no frontend test proves it"
	}
	if !strings.HasSuffix(a.Test, ".test.mjs") {
		return "the proof must be a frontend test (test/*.test.mjs)"
	}
	if !strings.Contains(a.Case, a.Method) {
		return "the test case must name " + a.Method
	}
	data, err := os.ReadFile(filepath.Join(frontend, "test", filepath.Base(a.Test)))
	if err != nil {
		return "no frontend test " + a.Test
	}
	body, ok := testCaseBody(string(data), a.Case)
	if !ok {
		return "the test has no case «" + a.Case + "»"
	}
	if !strings.Contains(body, a.Method) {
		return "the case does not name " + a.Method
	}
	switch {
	case strings.HasPrefix(a.Why, v2PendingHidden):
		if !containsAny(body, "v1only(", "v1only\\(", "!v1", "!v2", "$showPaid", "disabled={", "!== 2", "if (v2) return") {
			return "the case does not show the control is inactive on protocol 2"
		}
	case strings.HasPrefix(a.Why, v2PendingV1):
		if !containsAny(body, "!v2", "$showPaid", "not mounted") {
			return "the case does not show the screen is not mounted on protocol 2"
		}
	case strings.HasPrefix(a.Why, v2PendingBlock):
		if !containsAny(body, "Shell.svelte") {
			return "the case does not show the screen stays mounted on protocol 2"
		}
	}
	return ""
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// testCaseBody returns the text of one test('<title>' …) case.
func testCaseBody(src, title string) (string, bool) {
	marker := "test('" + title + "'"
	at := strings.Index(src, marker)
	if at < 0 {
		return "", false
	}
	rest := src[at+len(marker):]
	if next := strings.Index(rest, "\ntest("); next >= 0 {
		rest = rest[:next]
	}
	return rest, true
}

// v2PendingMethods returns the NodeApi methods answered by v2PendingBackend (by AST, not by grep).
func v2PendingMethods(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join("backends_v2_pending.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse backends_v2_pending.go: %v", err)
	}
	out := map[string]bool{}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
			continue
		}
		if receiverName(fn.Recv.List[0].Type) == "v2PendingBackend" {
			out[fn.Name.Name] = true
		}
	}
	return out
}

// v2ImplementingMethods returns every method declared on a protocol 2 receiver: a type whose name
// starts with "v2" (v2NetBackend, v2MsgBackend, v2NetVPN …). Those types are embedded in the node's
// v2 backends and override v2PendingBackend. Counting every method name in the package would let a
// same-named helper — on NodeApi or on a v1 backend — hide a stub.
func v2ImplementingMethods(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("list package files: %v", err)
	}
	fset := token.NewFileSet()
	out := map[string]bool{}
	for _, name := range files {
		if name == "backends_v2_pending.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
				continue
			}
			recv := receiverName(fn.Recv.List[0].Type)
			if strings.HasPrefix(recv, "v2") && recv != "v2PendingBackend" {
				out[fn.Name.Name] = true
			}
		}
	}
	return out
}

func receiverName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return receiverName(e.X)
	}
	return ""
}

// desktopFrontend is the desktop sources root, next to the core module.
func desktopFrontend(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..", "echofog-desktop-oss", "frontend")
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("desktop sources are not next to the core module: %v", err)
	}
	return root
}

// desktopAppCalls collects App.<Method>( call sites from the desktop sources by file, except the
// mock bridge (it is the development stand-in for every method and is not shipped).
func desktopAppCalls(t *testing.T) map[string]map[string][]string {
	t.Helper()
	root := filepath.Join(desktopFrontend(t), "src")
	mock := filepath.Join(root, "lib", "dev", "mock.js")
	out := map[string]map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".svelte" && ext != ".js" {
			return nil
		}
		if samePath(path, mock) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			for _, m := range appCallRe.FindAllStringSubmatch(line, -1) {
				if out[m[1]] == nil {
					out[m[1]] = map[string][]string{}
				}
				out[m[1]][rel] = append(out[m[1]][rel], strconv.Itoa(i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk desktop sources: %v", err)
	}
	return out
}

func samePath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		return false
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}
