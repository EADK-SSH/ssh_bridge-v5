package httpapi

import (
	"net/http"
	"sort"
	"strings"
)

// Handler 是路由处理器。
type Handler func(w http.ResponseWriter, r *http.Request)

// Router 是按「HTTP 方法 + 精确路径」匹配的最小路由器。
//
// 匹配规则：
//   - 路径精确匹配；同一路径支持多个方法（GET/POST）。
//   - 路径存在但方法不匹配 → 405 {"error":"method not allowed"}，并带 Allow 头。
//   - 路径不存在 → 404 {"error":"not found"}。
//
// 后续里程碑会在其上追加：固定路由表、动态路径处理器（/webui/*、/share/<path>、
// /agent-help/<name>）与路由基线导出（§4.3）。
type Router struct {
	exact    map[string]map[string]Handler
	routes   []RouteInfo
	prefixes []prefixRoute
}

type prefixRoute struct {
	prefix  string
	handler Handler
}

// RouteInfo 描述一条已注册路由（供 /operations、路由基线核对使用）。
type RouteInfo struct {
	Method string
	Path   string
}

// NewRouter 创建空路由器。
func NewRouter() *Router {
	return &Router{exact: make(map[string]map[string]Handler)}
}

// Handle 注册一条「方法 + 路径」路由。重复注册同一方法+路径会覆盖（便于兼容别名指向同一处理器）。
func (rt *Router) Handle(method, path string, h Handler) {
	if rt.exact[path] == nil {
		rt.exact[path] = make(map[string]Handler)
	}
	if _, exists := rt.exact[path][method]; !exists {
		rt.routes = append(rt.routes, RouteInfo{Method: method, Path: path})
	}
	rt.exact[path][method] = h
}

// Routes 返回已注册路由的副本（按注册顺序）。
func (rt *Router) Routes() []RouteInfo {
	out := make([]RouteInfo, len(rt.routes))
	copy(out, rt.routes)
	return out
}

// HandlePrefix 注册动态前缀处理器；只在固定路由未命中时按最长前缀匹配。
func (rt *Router) HandlePrefix(prefix string, h Handler) {
	for i := range rt.prefixes {
		if rt.prefixes[i].prefix == prefix {
			rt.prefixes[i].handler = h
			return
		}
	}
	rt.prefixes = append(rt.prefixes, prefixRoute{prefix: prefix, handler: h})
	sort.SliceStable(rt.prefixes, func(i, j int) bool { return len(rt.prefixes[i].prefix) > len(rt.prefixes[j].prefix) })
}

// ServeHTTP 实现 http.Handler。
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	methods, ok := rt.exact[r.URL.Path]
	if !ok {
		for _, pr := range rt.prefixes {
			if strings.HasPrefix(r.URL.Path, pr.prefix) {
				// 动态前缀当前均为静态资源/文档 GET 处理器，错误方法必须返回 405 而非落到处理器返回 200。
				if r.Method != http.MethodGet && r.Method != http.MethodHead {
					w.Header().Set("Allow", "GET")
					drainBody(r)
					WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				pr.handler(w, r)
				return
			}
		}
		// 先排空请求体再回 404/405：Windows 上带请求体却不读完就写响应并关连接，
		// 客户端会偶发收到 RST（WinError 10054）而读不到 JSON 错误体。
		drainBody(r)
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	if h, ok := methods[r.Method]; ok {
		h(w, r)
		return
	}
	// HEAD 复用 GET 处理器（net/http 会自动丢弃 body）。
	if r.Method == http.MethodHead {
		if h, ok := methods[http.MethodGet]; ok {
			h(w, r)
			return
		}
	}
	allow := make([]string, 0, len(methods))
	for m := range methods {
		allow = append(allow, m)
	}
	sort.Strings(allow)
	w.Header().Set("Allow", strings.Join(allow, ", "))
	drainBody(r)
	WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
}
