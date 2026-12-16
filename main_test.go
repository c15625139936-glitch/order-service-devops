// main_test.go —— 单元测试
//
// 这个文件的存在意义不只是“测对错”，更是第二阶段流水线的质量门禁：
// CNB 的 .cnb.yml 里会跑 go test ./...，任何一条断言失败，
// 流水线就红，镜像就不会被构建和发布。
//
// 全部用标准库 net/http/httptest 实现，零外部依赖。
// 关键点：httptest 在内存里模拟一次完整的 HTTP 往返，
// 不起真实端口、不用网络、毫秒级跑完。
package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 小工具：把一次请求打给 newMux()，返回记录器。
// 三个测试复用同一段逻辑，避免重复代码。
func doGet(path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)
	return rec
}

// 探针接口必须永远返回 200 + "ok"。
// 这条测试看着废话，但它是第三阶段的保命线：
// 如果哪天有人改了 /healthz 的行为，K8s 的 livenessProbe 会判定
// 容器已死，然后不停重启 Pod，形成 CrashLoopBackOff。
func TestHealthz(t *testing.T) {
	rec := doGet("/healthz")

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码期望 200，实际 %d", rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Fatalf("响应体期望 \"ok\"，实际 %q", rec.Body.String())
	}
}

// 正常订单：200 + 合法 JSON + 内容正确。
func TestGetOrderFound(t *testing.T) {
	rec := doGet("/api/orders/O1001")

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码期望 200，实际 %d", rec.Code)
	}

	// 校验 Content-Type，因为下游可能按它做解析
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("Content-Type 期望包含 application/json，实际 %q", ct)
	}

	var o Order
	if err := json.NewDecoder(rec.Body).Decode(&o); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if o.OrderID != "O1001" {
		t.Errorf("order_id 期望 O1001，实际 %q", o.OrderID)
	}
	if o.Amount != 128.50 {
		t.Errorf("amount 期望 128.50，实际 %v", o.Amount)
	}
	if o.Status != "PAID" {
		t.Errorf("status 期望 PAID，实际 %q", o.Status)
	}
}

// 不存在的订单：404，并且 errCount 必须 +1。
//
// 为什么用「前后差值」而不是断言绝对数值？
// 因为 errCount 是包级全局变量，同一进程里其他测试也可能改它，
// 断言绝对值会让测试之间产生顺序依赖——这种测试换台机器跑就红。
func TestGetOrderNotFound(t *testing.T) {
	before := errCount.Load()

	rec := doGet("/api/orders/O9999")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("状态码期望 404，实际 %d", rec.Code)
	}
	if got := errCount.Load(); got != before+1 {
		t.Errorf("errCount 期望 %d，实际 %d", before+1, got)
	}
}

// metrics 端点必须输出 Prometheus 能解析的格式。
//
// 这里不校验具体数值（数值随运行状态变化），只校验三件结构性的东西：
// 每个指标都有 # TYPE 声明、Content-Type 正确。
// 因为缺了 # TYPE，Prometheus 会把指标当成 untyped，
// 后续所有 rate() / histogram_quantile() 查询都会失效。
func TestMetricsFormat(t *testing.T) {
	rec := doGet("/metrics")

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码期望 200，实际 %d", rec.Code)
	}

	ct := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type 期望 text/plain 开头，实际 %q", ct)
	}

	body := rec.Body.String()
	required := []string{
		"# TYPE app_requests_total counter",
		"# TYPE app_errors_total counter",
		"# TYPE app_uptime_seconds gauge",
		"app_requests_total ",
		"app_errors_total ",
		"app_uptime_seconds ",
	}
	for _, want := range required {
		if !strings.Contains(body, want) {
			t.Errorf("响应缺少 %q", want)
		}
	}
}
