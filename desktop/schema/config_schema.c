/*
 * config_schema.c — 配置参数合法性检测的唯一实现
 *
 * 与 include/config_schema.h 配套：
 *   - 由 X-Macro 生成全部 20 个分组 / 150 个字段的只读表；
 *   - 提供文本值校验（桌面端详细配置逐项调用）与整份 JSON 配置校验
 *     （后端 config_load / 保存配置时调用）；
 *   - 范围、枚举、IPv4/CIDR24、JSON 数组、布尔、登录候选等规则全部以
 *     config_schema.h 中的声明为准，其他模块不再重复硬编码。
 */
#include "config_schema.h"

#include <cjson/cJSON.h>
#include <ctype.h>
#include <errno.h>
#include <limits.h>
#include <math.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* ---------- 由头文件 X-Macro 生成的只读表 ---------- */
static const CfgSchemaGroup kCfgSchemaGroups[] = {
#define CFG_GROUP_ROW(id, section, gkind, prefix, label) {id, section, gkind, prefix, label},
    CFG_SCHEMA_GROUPS(CFG_GROUP_ROW)
#undef CFG_GROUP_ROW
};

static const CfgSchemaField kCfgSchemaFields[] = {
#define CFG_FIELD_ROW(grp, key, type, ui, flags, def, mn, mx, opts, label, hint) \
    {grp, key, type, ui, flags, def, (double)(mn), (double)(mx), opts, label, hint},
    CFG_SCHEMA_FIELDS(CFG_FIELD_ROW)
#undef CFG_FIELD_ROW
};

#define CFG_GROUP_COUNT (sizeof(kCfgSchemaGroups) / sizeof(kCfgSchemaGroups[0]))
#define CFG_FIELD_COUNT (sizeof(kCfgSchemaFields) / sizeof(kCfgSchemaFields[0]))

const CfgSchemaGroup *config_schema_groups(size_t *count) {
    if (count) *count = CFG_GROUP_COUNT;
    return kCfgSchemaGroups;
}

const CfgSchemaField *config_schema_fields(size_t *count) {
    if (count) *count = CFG_FIELD_COUNT;
    return kCfgSchemaFields;
}

const CfgSchemaGroup *config_schema_find_group(int grp) {
    size_t i;
    for (i = 0; i < CFG_GROUP_COUNT; ++i)
        if (kCfgSchemaGroups[i].id == grp) return &kCfgSchemaGroups[i];
    return NULL;
}

const CfgSchemaField *config_schema_find_field(int grp, const char *key) {
    size_t i;
    if (!key) return NULL;
    for (i = 0; i < CFG_FIELD_COUNT; ++i)
        if (kCfgSchemaFields[i].grp == grp && strcmp(kCfgSchemaFields[i].key, key) == 0)
            return &kCfgSchemaFields[i];
    return NULL;
}

static int config_schema_path_has_dotdot(const char *path) {
    const char *p = path;
    if (!p) return 0;
    while (*p == ' ' || *p == '\t') p++;
    while (*p) {
        const char *start;
        size_t n;
        while (*p == '/' || *p == '\\') p++;
        if (!*p) break;
        start = p;
        while (*p && *p != '/' && *p != '\\') p++;
        n = (size_t)(p - start);
        if (n == 2 && start[0] == '.' && start[1] == '.') return 1;
    }
    return 0;
}

static int cfg_field_rejects_dotdot(const CfgSchemaField *f) {
    if (!f) return 0;
    if (f->type == CFG_T_PATH) return 1;
    if (f->flags & CFG_F_NFS_ALIAS) return 1;
    if (f->grp == CFG_G_NFS && f->key && strcmp(f->key, "alias") == 0) return 1;
    return 0;
}

/* ---------- 通用小工具 ---------- */
static void cfg_err(char *err, size_t cap, const char *fmt, ...) {
    va_list ap;
    if (!err || cap == 0) return;
    va_start(ap, fmt);
    vsnprintf(err, cap, fmt, ap);
    va_end(ap);
    err[cap - 1] = '\0';
}

static void cfg_trim_view(const char *s, const char **out, size_t *out_len) {
    const char *a = s ? s : "";
    const char *b;
    while (*a && isspace((unsigned char)*a)) ++a;
    b = a + strlen(a);
    while (b > a && isspace((unsigned char)b[-1])) --b;
    if (out) *out = a;
    if (out_len) *out_len = (size_t)(b - a);
}

static char *cfg_dup_trimmed(const char *s) {
    const char *p;
    size_t n;
    char *out;
    cfg_trim_view(s, &p, &n);
    out = (char *)malloc(n + 1);
    if (!out) return NULL;
    if (n) memcpy(out, p, n);
    out[n] = '\0';
    return out;
}

static int cfg_ascii_casecmp(const char *a, const char *b) {
    unsigned char ca, cb;
    if (!a) a = "";
    if (!b) b = "";
    while (*a || *b) {
        ca = (unsigned char)tolower((unsigned char)*a);
        cb = (unsigned char)tolower((unsigned char)*b);
        if (ca != cb) return (int)ca - (int)cb;
        if (!*a) break;
        ++a;
        ++b;
    }
    return 0;
}

static int cfg_out_copy(const char *s, char *out, size_t cap) {
    size_t n;
    if (!out || cap == 0) return 1;
    if (!s) s = "";
    n = strlen(s);
    if (n >= cap) return 0;
    memcpy(out, s, n + 1);
    return 1;
}

static int cfg_parse_ll(const char *text, long long *out) {
    const char *p;
    size_t n;
    char buf[64];
    char *end = NULL;
    long long v;
    cfg_trim_view(text, &p, &n);
    if (n == 0 || n >= sizeof(buf)) return 0;
    memcpy(buf, p, n);
    buf[n] = '\0';
    errno = 0;
    v = strtoll(buf, &end, 10);
    if (errno == ERANGE || end == buf || (end && *end != '\0')) return 0;
    if (out) *out = v;
    return 1;
}

static int cfg_parse_dbl(const char *text, double *out) {
    const char *p;
    size_t n;
    char buf[96];
    char *end = NULL;
    double v;
    cfg_trim_view(text, &p, &n);
    if (n == 0 || n >= sizeof(buf)) return 0;
    memcpy(buf, p, n);
    buf[n] = '\0';
    errno = 0;
    v = strtod(buf, &end);
    if (errno == ERANGE || end == buf || (end && *end != '\0') || !isfinite(v)) return 0;
    if (out) *out = v;
    return 1;
}

static void cfg_format_double(double v, char *out, size_t cap) {
    if (!out || cap == 0) return;
    if (isfinite(v) && fabs(v - floor(v + 0.5)) < 1e-9)
        snprintf(out, cap, "%lld", (long long)floor(v + 0.5));
    else
        snprintf(out, cap, "%.6g", v);
}

static void cfg_options_display(const char *options, char *out, size_t cap) {
    size_t j = 0;
    const char *p;
    if (!out || cap == 0) return;
    if (!options) options = "";
    for (p = options; *p && j + 1 < cap; ++p) out[j++] = (*p == '|') ? '/' : *p;
    out[j] = '\0';
}

/* ---------- 基础合法性判断 ---------- */
static int cfg_is_ipv4_impl(const char *s) {
    const char *p = s;
    int part;
    if (!s || !s[0]) return 0;
    for (part = 0; part < 4; ++part) {
        int digits = 0;
        int v = 0;
        if (!isdigit((unsigned char)*p)) return 0;
        while (isdigit((unsigned char)*p)) {
            if (++digits > 3) return 0;
            v = v * 10 + (*p - '0');
            if (v > 255) return 0;
            ++p;
        }
        if (part < 3) {
            if (*p != '.') return 0;
            ++p;
        }
    }
    return *p == '\0';
}

static int cfg_is_cidr24_impl(const char *s) {
    const char *slash;
    const char *last;
    const char *p;
    size_t ip_len;
    char ip[64];
    int bits = 0;
    int last_octet;
    if (!s || !s[0]) return 0;
    slash = strchr(s, '/');
    if (!slash || strchr(slash + 1, '/')) return 0;
    ip_len = (size_t)(slash - s);
    if (ip_len == 0 || ip_len >= sizeof(ip)) return 0;
    memcpy(ip, s, ip_len);
    ip[ip_len] = '\0';
    if (!cfg_is_ipv4_impl(ip)) return 0;
    last = strrchr(ip, '.');
    if (!last) return 0;
    last_octet = atoi(last + 1);
    if (last_octet != 0) return 0;
    p = slash + 1;
    if (!*p) return 0;
    for (; *p; ++p) {
        if (!isdigit((unsigned char)*p)) return 0;
        bits = bits * 10 + (*p - '0');
        if (bits > 1000) return 0;
    }
    return bits == 24;
}

int config_schema_is_ipv4(const char *text) { return cfg_is_ipv4_impl(text); }
int config_schema_is_cidr24(const char *text) { return cfg_is_cidr24_impl(text); }

int config_schema_option_has(const char *options, const char *value) {
    const char *p;
    size_t vlen;
    if (!options || !options[0]) return 1;
    if (!value) value = "";
    vlen = strlen(value);
    p = options;
    for (;;) {
        const char *e = strchr(p, '|');
        size_t n = e ? (size_t)(e - p) : strlen(p);
        if (n == vlen && memcmp(p, value, n) == 0) return 1;
        if (!e) break;
        p = e + 1;
    }
    return 0;
}

static int cfg_text_to_bool_impl(const char *text) {
    const char *p;
    size_t n;
    char buf[8];
    size_t i;
    cfg_trim_view(text, &p, &n);
    if (n == 0 || n >= sizeof(buf)) return 0;
    for (i = 0; i < n; ++i) buf[i] = (char)tolower((unsigned char)p[i]);
    buf[n] = '\0';
    return strcmp(buf, "true") == 0 || strcmp(buf, "1") == 0 ||
           strcmp(buf, "yes") == 0 || strcmp(buf, "on") == 0;
}

int config_schema_text_to_bool(const char *text) { return cfg_text_to_bool_impl(text); }

int config_schema_parse_bool_strict(const char *text, int *out) {
    const char *p;
    size_t n;
    char buf[8];
    size_t i;
    cfg_trim_view(text, &p, &n);
    if (n == 0 || n >= sizeof(buf)) return 0;
    for (i = 0; i < n; ++i) buf[i] = (char)tolower((unsigned char)p[i]);
    buf[n] = '\0';
    if (strcmp(buf, "true") == 0 || strcmp(buf, "1") == 0 ||
        strcmp(buf, "yes") == 0 || strcmp(buf, "on") == 0) {
        if (out) *out = 1;
        return 1;
    }
    if (strcmp(buf, "false") == 0 || strcmp(buf, "0") == 0 ||
        strcmp(buf, "no") == 0 || strcmp(buf, "off") == 0) {
        if (out) *out = 0;
        return 1;
    }
    return 0;
}

/* ---------- 板网 TCP 转发多局域网规则校验 ---------- */
typedef struct {
    char cidr[64];
    int port_base;
} CfgTcpRuleCheck;

static int cfg_ipv4_bytes(const char *s, unsigned char out[4]) {
    unsigned a, b, c, d;
    char tail;
    if (!s || sscanf(s, "%u.%u.%u.%u%c", &a, &b, &c, &d, &tail) != 4) return 0;
    if (a > 255 || b > 255 || c > 255 || d > 255) return 0;
    out[0] = (unsigned char)a; out[1] = (unsigned char)b;
    out[2] = (unsigned char)c; out[3] = (unsigned char)d;
    return 1;
}

static int cfg_ipv4_in_cidr(const char *ip, const char *cidr) {
    unsigned char a[4], b[4];
    unsigned x0, x1, x2, x3;
    if (!cfg_ipv4_bytes(ip, a) || !cfg_is_cidr24_impl(cidr)) return 0;
    if (sscanf(cidr, "%u.%u.%u.%u", &x0, &x1, &x2, &x3) != 4) return 0;
    b[0] = (unsigned char)x0; b[1] = (unsigned char)x1;
    b[2] = (unsigned char)x2; b[3] = (unsigned char)x3;
    return a[0] == b[0] && a[1] == b[1] && a[2] == b[2];
}

static int cfg_json_int_field(cJSON *v, long long *out) {
    if (!v) return 0;
    if (cJSON_IsNumber(v)) {
        double d = v->valuedouble;
        if (!isfinite(d) || floor(d) != d) return 0;
        if (d < (double)LLONG_MIN || d > (double)LLONG_MAX) return 0;
        *out = (long long)d;
        return 1;
    }
    if (cJSON_IsString(v) && v->valuestring) return cfg_parse_ll(v->valuestring, out);
    return 0;
}

static void cfg_trim_copy(const char *s, char *out, size_t cap) {
    const char *p;
    size_t n;
    if (!out || cap == 0) return;
    cfg_trim_view(s, &p, &n);
    if (n >= cap) n = cap ? cap - 1 : 0;
    if (n) memcpy(out, p, n);
    out[n] = '\0';
}

/*
 * 校验 tcp_forward.rules 数组：每条规则必须有 cidr / port_base，
 * 可选 target_port / listen_ip / host_ip / enable。规则之间：
 *   - 网段不得重复；
 *   - 每条占 [port_base, port_base+255] 共 256 个端口，区间不得重叠。
 */
static int cfg_validate_tcp_rules_array(cJSON *arr, const char *path,
                                        char *err, size_t errcap) {
    CfgTcpRuleCheck seen[CFG_TCP_FWD_MAX_RULES];
    int n = 0, idx = 0;
    cJSON *it = NULL;
    const char *basepath = path && path[0] ? path : "tcp_forward.rules";
    if (!cJSON_IsArray(arr)) {
        cfg_err(err, errcap, "%s 非法：必须是 JSON 数组", basepath);
        return CFG_VALID_ERR_JSON_ARRAY;
    }
    cJSON_ArrayForEach(it, arr) {
        cJSON *v;
        char cidr[64] = {0};
        char tmp[128] = {0};
        long long pb = 0;
        if (n >= CFG_TCP_FWD_MAX_RULES) {
            cfg_err(err, errcap, "%s 非法：最多 %d 条局域网转发规则", basepath,
                    CFG_TCP_FWD_MAX_RULES);
            return CFG_VALID_ERR_RANGE;
        }
        if (!cJSON_IsObject(it)) {
            cfg_err(err, errcap, "%s[%d] 非法：规则项需为 JSON 对象", basepath, idx);
            return CFG_VALID_ERR_STRUCT;
        }
        v = cJSON_GetObjectItemCaseSensitive(it, "cidr");
        if (!cJSON_IsString(v) || !v->valuestring) {
            cfg_err(err, errcap, "%s[%d] 非法：缺少字符串 cidr（a.b.c.0/24）", basepath, idx);
            return CFG_VALID_ERR_CIDR24;
        }
        cfg_trim_copy(v->valuestring, cidr, sizeof(cidr));
        if (!cfg_is_cidr24_impl(cidr)) {
            cfg_err(err, errcap, "%s[%d].cidr 非法：需 a.b.c.0/24", basepath, idx);
            return CFG_VALID_ERR_CIDR24;
        }
        v = cJSON_GetObjectItemCaseSensitive(it, "port_base");
        if (!v || !cfg_json_int_field(v, &pb)) {
            cfg_err(err, errcap, "%s[%d] 非法：缺少整数 port_base", basepath, idx);
            return CFG_VALID_ERR_TYPE;
        }
        if (pb < CFG_PORT_MIN || pb > 65280 || pb + 255 > 65535) {
            cfg_err(err, errcap, "%s[%d].port_base 非法：需 1–65280（+255 ≤ 65535）", basepath, idx);
            return CFG_VALID_ERR_RANGE;
        }
        v = cJSON_GetObjectItemCaseSensitive(it, "target_port");
        if (v) {
            long long tp = 0;
            if (!cfg_json_int_field(v, &tp) || tp < CFG_PORT_MIN || tp > CFG_PORT_MAX) {
                cfg_err(err, errcap, "%s[%d].target_port 非法：需 1–65535", basepath, idx);
                return CFG_VALID_ERR_RANGE;
            }
        }
        v = cJSON_GetObjectItemCaseSensitive(it, "listen_ip");
        if (v) {
            if (!cJSON_IsString(v) || !v->valuestring) {
                cfg_err(err, errcap, "%s[%d].listen_ip 非法：需 IPv4 或空字符串", basepath, idx);
                return CFG_VALID_ERR_IPV4;
            }
            cfg_trim_copy(v->valuestring, tmp, sizeof(tmp));
            if (tmp[0] && !cfg_is_ipv4_impl(tmp)) {
                cfg_err(err, errcap, "%s[%d].listen_ip 非法：需 IPv4 或空字符串", basepath, idx);
                return CFG_VALID_ERR_IPV4;
            }
        }
        v = cJSON_GetObjectItemCaseSensitive(it, "host_ip");
        if (v) {
            if (!cJSON_IsString(v) || !v->valuestring) {
                cfg_err(err, errcap, "%s[%d].host_ip 非法：需 IPv4 或空字符串", basepath, idx);
                return CFG_VALID_ERR_IPV4;
            }
            cfg_trim_copy(v->valuestring, tmp, sizeof(tmp));
            if (tmp[0] && (!cfg_is_ipv4_impl(tmp) || !cfg_ipv4_in_cidr(tmp, cidr))) {
                cfg_err(err, errcap, "%s[%d].host_ip 非法：须为 %s 内的 IPv4 或空", basepath, idx, cidr);
                return CFG_VALID_ERR_IPV4;
            }
        }
        v = cJSON_GetObjectItemCaseSensitive(it, "enable");
        if (v) {
            int bv = 0, ok = 0;
            if (cJSON_IsBool(v)) ok = 1;
            else if (cJSON_IsNumber(v)) ok = (v->valuedouble == 0.0 || v->valuedouble == 1.0);
            else if (cJSON_IsString(v) && v->valuestring)
                ok = config_schema_parse_bool_strict(v->valuestring, &bv);
            if (!ok) {
                cfg_err(err, errcap, "%s[%d].enable 非法：需布尔值", basepath, idx);
                return CFG_VALID_ERR_TYPE;
            }
        }
        {
            int j;
            for (j = 0; j < n; ++j) {
                if (strcmp(seen[j].cidr, cidr) == 0) {
                    cfg_err(err, errcap, "%s[%d] 非法：网段 %s 与第 %d 条重复",
                            basepath, idx, cidr, j + 1);
                    return CFG_VALID_ERR_STRUCT;
                }
                if (pb <= (long long)seen[j].port_base + 255 &&
                    (long long)seen[j].port_base <= pb + 255) {
                    cfg_err(err, errcap,
                            "%s[%d] 非法：端口区间 %lld–%lld 与第 %d 条(%d–%d)重叠",
                            basepath, idx, pb, pb + 255, j + 1, seen[j].port_base,
                            seen[j].port_base + 255);
                    return CFG_VALID_ERR_RANGE;
                }
            }
        }
        snprintf(seen[n].cidr, sizeof(seen[n].cidr), "%s", cidr);
        seen[n].port_base = (int)pb;
        n++;
        idx++;
    }
    return CFG_VALID_OK;
}

static int cfg_field_is_tcp_rules(const CfgSchemaField *f) {
    return f && f->grp == CFG_G_TCP_FORWARD && f->key && strcmp(f->key, "rules") == 0;
}

/* 主规则（board_net.cidr + tcp_forward.port_base）与 rules 数组之间的冲突检查 */
static int cfg_validate_tcp_cross(cJSON *root, char *err, size_t errcap) {
    cJSON *bn = cJSON_GetObjectItemCaseSensitive(root, "board_net");
    cJSON *tf = cJSON_GetObjectItemCaseSensitive(root, "tcp_forward");
    cJSON *v, *rules;
    char cidr[64] = {0};
    long long pb = 22000;
    int extra = 0;
    if (!tf || !cJSON_IsObject(tf)) return CFG_VALID_OK;
    rules = cJSON_GetObjectItemCaseSensitive(tf, "rules");
    if (rules && cJSON_IsArray(rules)) {
        cJSON *it = NULL;
        cJSON_ArrayForEach(it, rules) {
            cJSON *v2 = cJSON_GetObjectItemCaseSensitive(it, "cidr");
            if (cJSON_IsString(v2) && v2->valuestring) extra++;
        }
    }
    if (bn) {
        v = cJSON_GetObjectItemCaseSensitive(bn, "cidr");
        if (cJSON_IsString(v) && v->valuestring) cfg_trim_copy(v->valuestring, cidr, sizeof(cidr));
    }
    if (!cidr[0]) return CFG_VALID_OK;
    if (extra + 1 > CFG_TCP_FWD_MAX_RULES) {
        cfg_err(err, errcap,
                "tcp_forward 非法：主网段加 rules 共 %d 条，最多 %d 条局域网规则",
                extra + 1, CFG_TCP_FWD_MAX_RULES);
        return CFG_VALID_ERR_RANGE;
    }
    v = cJSON_GetObjectItemCaseSensitive(tf, "port_base");
    if (v) {
        long long t = 0;
        if (cfg_json_int_field(v, &t)) pb = t;
    }
    if (rules && cJSON_IsArray(rules)) {
        cJSON *it = NULL;
        int idx = 0;
        cJSON_ArrayForEach(it, rules) {
            cJSON *rc = cJSON_GetObjectItemCaseSensitive(it, "cidr");
            cJSON *rp = cJSON_GetObjectItemCaseSensitive(it, "port_base");
            char rcidr[64] = {0};
            long long rpb = 0;
            if (cJSON_IsString(rc) && rc->valuestring)
                cfg_trim_copy(rc->valuestring, rcidr, sizeof(rcidr));
            cfg_json_int_field(rp, &rpb);
            if (rcidr[0] && strcmp(rcidr, cidr) == 0) {
                cfg_err(err, errcap,
                        "tcp_forward.rules[%d] 非法：网段 %s 与主规则 board_net.cidr 重复",
                        idx, rcidr);
                return CFG_VALID_ERR_STRUCT;
            }
            if (rpb > 0 && pb > 0 && rpb <= pb + 255 && pb <= rpb + 255) {
                cfg_err(err, errcap,
                        "tcp_forward.rules[%d] 非法：端口区间 %lld–%lld 与主规则 port_base %lld(%lld–%lld)重叠",
                        idx, rpb, rpb + 255, pb, pb, pb + 255);
                return CFG_VALID_ERR_RANGE;
            }
            idx++;
        }
    }
    return CFG_VALID_OK;
}

/* ---------- 单字段文本值校验 ---------- */
static int cfg_validate_json_text(const CfgSchemaField *f, const char *text,
                                  char *normalized, size_t normalized_cap,
                                  char *err, size_t errcap) {
    const char *label = f->label ? f->label : f->key;
    char *t = cfg_dup_trimmed(text);
    cJSON *j;
    char *printed;
    if (!t) {
        cfg_err(err, errcap, "内存不足");
        return CFG_VALID_ERR_STRUCT;
    }
    if (!t[0]) {
        free(t);
        t = (char *)malloc(3);
        if (!t) {
            cfg_err(err, errcap, "内存不足");
            return CFG_VALID_ERR_STRUCT;
        }
        memcpy(t, "[]", 3);
    }
    j = cJSON_Parse(t);
    free(t);
    if (!j) {
        cfg_err(err, errcap, "%s JSON 非法，请检查括号/引号/逗号", label);
        return CFG_VALID_ERR_JSON_PARSE;
    }
    if ((f->flags & CFG_F_JSON_ARRAY) && !cJSON_IsArray(j)) {
        cJSON_Delete(j);
        cfg_err(err, errcap, "%s 必须是 JSON 数组", label);
        return CFG_VALID_ERR_JSON_ARRAY;
    }
    if (cfg_field_is_tcp_rules(f)) {
        int rc = cfg_validate_tcp_rules_array(j, "tcp_forward.rules", err, errcap);
        if (rc != CFG_VALID_OK) {
            cJSON_Delete(j);
            return rc;
        }
    }
    printed = cJSON_PrintUnformatted(j);
    cJSON_Delete(j);
    if (!printed) {
        cfg_err(err, errcap, "%s 归一化失败", label);
        return CFG_VALID_ERR_STRUCT;
    }
    if (!cfg_out_copy(printed, normalized, normalized_cap)) {
        free(printed);
        cfg_err(err, errcap, "%s 归一化结果过长", label);
        return CFG_VALID_ERR_STRUCT;
    }
    free(printed);
    return CFG_VALID_OK;
}

int config_schema_validate_value(const CfgSchemaField *f, const char *text,
                                 char *normalized, size_t normalized_cap,
                                 char *err, size_t errcap) {
    const char *label;
    const char *p;
    size_t n;
    char buf[128];
    if (err && errcap) err[0] = '\0';
    if (normalized && normalized_cap) normalized[0] = '\0';
    if (!f) {
        cfg_err(err, errcap, "未知配置项");
        return CFG_VALID_ERR_UNKNOWN;
    }
    if (!text) text = "";
    label = f->label ? f->label : f->key;

    if (f->type == CFG_T_BOOL) {
        const char *v = cfg_text_to_bool_impl(text) ? "true" : "false";
        if (!cfg_out_copy(v, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 归一化结果过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }
    if (f->type == CFG_T_CREDS) {
        if (!cfg_out_copy(text, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 内容过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }
    if (f->type == CFG_T_JSON)
        return cfg_validate_json_text(f, text, normalized, normalized_cap, err, errcap);

    if (f->flags & CFG_F_IPV4) {
        cfg_trim_view(text, &p, &n);
        if (n >= sizeof(buf)) {
            cfg_err(err, errcap, "%s非法：需 IPv4 或空", label);
            return CFG_VALID_ERR_IPV4;
        }
        memcpy(buf, p, n);
        buf[n] = '\0';
        if (n > 0 && cfg_ascii_casecmp(buf, "auto") != 0 && !cfg_is_ipv4_impl(buf)) {
            cfg_err(err, errcap, "%s非法：需 IPv4 或空", label);
            return CFG_VALID_ERR_IPV4;
        }
        if (!cfg_out_copy(buf, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 归一化结果过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }
    if (f->flags & CFG_F_CIDR24) {
        cfg_trim_view(text, &p, &n);
        if (n >= sizeof(buf)) {
            cfg_err(err, errcap, "%s非法：需 a.b.c.0/24 或空", label);
            return CFG_VALID_ERR_CIDR24;
        }
        memcpy(buf, p, n);
        buf[n] = '\0';
        if (n > 0 && !cfg_is_cidr24_impl(buf)) {
            cfg_err(err, errcap, "%s非法：需 a.b.c.0/24 或空", label);
            return CFG_VALID_ERR_CIDR24;
        }
        if (!cfg_out_copy(buf, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 归一化结果过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }
    /* S103-BUG-19：NFS export_alias 与 /nfs/config 保持同一规则，防止 /config/full
       与桌面详细配置绕过校验写入非法挂载别名。 */
    if (f->flags & CFG_F_NFS_ALIAS) {
        cfg_trim_view(text, &p, &n);
        if (n >= sizeof(buf) || n == 0 || p[0] != '/' || n == 1) {
            cfg_err(err, errcap, "%s非法：需以 / 开头且不能只有 /", label);
            return CFG_VALID_ERR_TYPE;
        }
        memcpy(buf, p, n);
        buf[n] = '\0';
        if (config_schema_path_has_dotdot(buf)) {
            cfg_err(err, errcap, "%s非法：路径不得包含 .. 段", label);
            return CFG_VALID_ERR_TYPE;
        }
        if (!cfg_out_copy(buf, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 归一化结果过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }

    if (f->type == CFG_T_INT) {
        long long v = 0;
        char num[32];
        cfg_trim_view(text, &p, &n);
        if (n == 0 && f->minval <= 0) {
            v = 0;
        } else if (!cfg_parse_ll(text, &v)) {
            if (f->key && strcmp(f->key, "buffer_size") == 0)
                cfg_err(err, errcap, "日志缓冲非法：需 ≥65536（建议 ≤1073741824）");
            else
                cfg_err(err, errcap, "%s非法：需 %lld–%lld", label,
                        (long long)f->minval, (long long)f->maxval);
            return CFG_VALID_ERR_RANGE;
        }
        if ((double)v < f->minval || (double)v > f->maxval) {
            if (f->key && strcmp(f->key, "buffer_size") == 0)
                cfg_err(err, errcap, "日志缓冲非法：需 ≥65536（建议 ≤1073741824）");
            else
                cfg_err(err, errcap, "%s非法：需 %lld–%lld", label,
                        (long long)f->minval, (long long)f->maxval);
            return CFG_VALID_ERR_RANGE;
        }
        snprintf(num, sizeof(num), "%lld", v);
        if (f->ui == CFG_UI_COMBO && f->options && f->options[0] &&
            !config_schema_option_has(f->options, num)) {
            char opts[256];
            cfg_options_display(f->options, opts, sizeof(opts));
            cfg_err(err, errcap, "%s非法：请从下拉选项 %s 中选择", label, opts);
            return CFG_VALID_ERR_OPTION;
        }
        if (!cfg_out_copy(num, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 归一化结果过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }

    if (f->type == CFG_T_DBL) {
        double v = 0;
        char num[64];
        cfg_trim_view(text, &p, &n);
        if (n == 0 && f->minval <= 0) {
            v = 0;
        } else if (!cfg_parse_dbl(text, &v)) {
            cfg_err(err, errcap, "%s非法：需数字", label);
            return CFG_VALID_ERR_TYPE;
        }
        if (v < f->minval || v > f->maxval) {
            char mn[64], mx[64];
            cfg_format_double(f->minval, mn, sizeof(mn));
            cfg_format_double(f->maxval, mx, sizeof(mx));
            cfg_err(err, errcap, "%s非法：需 %s–%s", label, mn, mx);
            return CFG_VALID_ERR_RANGE;
        }
        cfg_format_double(v, num, sizeof(num));
        if (!cfg_out_copy(num, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 归一化结果过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }

    if (f->ui == CFG_UI_COMBO &&
        (f->type == CFG_T_ENUM || f->type == CFG_T_STR || f->type == CFG_T_INT)) {
        cfg_trim_view(text, &p, &n);
        if (n >= sizeof(buf)) {
            char opts[256];
            cfg_options_display(f->options, opts, sizeof(opts));
            cfg_err(err, errcap, "%s非法：请从下拉选项 %s 中选择", label, opts);
            return CFG_VALID_ERR_OPTION;
        }
        memcpy(buf, p, n);
        buf[n] = '\0';
        if (!config_schema_option_has(f->options, buf)) {
            char opts[256];
            cfg_options_display(f->options, opts, sizeof(opts));
            cfg_err(err, errcap, "%s非法：请从下拉选项 %s 中选择", label, opts);
            return CFG_VALID_ERR_OPTION;
        }
        if (!cfg_out_copy(buf, normalized, normalized_cap)) {
            cfg_err(err, errcap, "%s 归一化结果过长", label);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }

    if (!cfg_out_copy(text, normalized, normalized_cap)) {
        cfg_err(err, errcap, "%s 内容过长", label);
        return CFG_VALID_ERR_STRUCT;
    }
    if (cfg_field_rejects_dotdot(f) && config_schema_path_has_dotdot(text)) {
        cfg_err(err, errcap, "%s非法：路径不得包含 .. 段", label);
        return CFG_VALID_ERR_TYPE;
    }
    return CFG_VALID_OK;
}

/* ---------- 整份 JSON 配置校验 ---------- */
static int cfg_legacy_zero_allowed(const CfgSchemaField *f, long long v) {
    if (v != 0 || !f) return 0;
    if (f->grp == CFG_G_TUNNEL &&
        (strcmp(f->key, "server_port") == 0 || strcmp(f->key, "http_port") == 0))
        return 1;
    return 0;
}

static int cfg_validate_node(const CfgSchemaField *f, cJSON *v, const char *path,
                             char *err, size_t errcap) {
    const char *label = f->label ? f->label : f->key;
    if (!v) return CFG_VALID_OK;

    if (f->type == CFG_T_BOOL) {
        int dummy = 0;
        int ok = 0;
        if (cJSON_IsBool(v))
            ok = 1;
        else if (cJSON_IsNumber(v))
            ok = (v->valuedouble == 0.0 || v->valuedouble == 1.0);
        else if (cJSON_IsString(v) && v->valuestring)
            ok = config_schema_parse_bool_strict(v->valuestring, &dummy);
        if (!ok) {
            cfg_err(err, errcap, "%s（%s）非法：需布尔值", path, label);
            return CFG_VALID_ERR_TYPE;
        }
        return CFG_VALID_OK;
    }

    if (f->type == CFG_T_INT) {
        long long n = 0;
        int have = 0;
        if (cJSON_IsNumber(v)) {
            double d = v->valuedouble;
            if (!isfinite(d) || floor(d) != d) {
                cfg_err(err, errcap, "%s（%s）非法：需整数", path, label);
                return CFG_VALID_ERR_TYPE;
            }
            if (d < (double)LLONG_MIN || d > (double)LLONG_MAX) {
                cfg_err(err, errcap, "%s（%s）非法：超出整数范围", path, label);
                return CFG_VALID_ERR_RANGE;
            }
            n = (long long)d;
            have = 1;
        } else if (cJSON_IsString(v) && v->valuestring) {
            have = cfg_parse_ll(v->valuestring, &n);
            if (!have) {
                cfg_err(err, errcap, "%s（%s）非法：需整数", path, label);
                return CFG_VALID_ERR_TYPE;
            }
        } else {
            cfg_err(err, errcap, "%s（%s）非法：需整数", path, label);
            return CFG_VALID_ERR_TYPE;
        }
        if (have && !cfg_legacy_zero_allowed(f, n) &&
            ((double)n < f->minval || (double)n > f->maxval)) {
            cfg_err(err, errcap, "%s（%s）非法：需 %lld–%lld", path, label,
                    (long long)f->minval, (long long)f->maxval);
            return CFG_VALID_ERR_RANGE;
        }
        if (have && f->ui == CFG_UI_COMBO && f->options && f->options[0]) {
            char num[32];
            snprintf(num, sizeof(num), "%lld", n);
            if (!config_schema_option_has(f->options, num)) {
                char opts[256];
                cfg_options_display(f->options, opts, sizeof(opts));
                cfg_err(err, errcap, "%s（%s）非法：请从下拉选项 %s 中选择", path, label, opts);
                return CFG_VALID_ERR_OPTION;
            }
        }
        return CFG_VALID_OK;
    }

    if (f->type == CFG_T_DBL) {
        double d = 0;
        if (cJSON_IsNumber(v)) {
            d = v->valuedouble;
            if (!isfinite(d)) {
                cfg_err(err, errcap, "%s（%s）非法：需数字", path, label);
                return CFG_VALID_ERR_TYPE;
            }
        } else if (cJSON_IsString(v) && v->valuestring) {
            if (!cfg_parse_dbl(v->valuestring, &d)) {
                cfg_err(err, errcap, "%s（%s）非法：需数字", path, label);
                return CFG_VALID_ERR_TYPE;
            }
        } else {
            cfg_err(err, errcap, "%s（%s）非法：需数字", path, label);
            return CFG_VALID_ERR_TYPE;
        }
        if (d < f->minval || d > f->maxval) {
            char mn[64], mx[64];
            cfg_format_double(f->minval, mn, sizeof(mn));
            cfg_format_double(f->maxval, mx, sizeof(mx));
            cfg_err(err, errcap, "%s（%s）非法：需 %s–%s", path, label, mn, mx);
            return CFG_VALID_ERR_RANGE;
        }
        return CFG_VALID_OK;
    }

    if (f->type == CFG_T_JSON) {
        if ((f->flags & CFG_F_JSON_ARRAY) && !cJSON_IsArray(v)) {
            cfg_err(err, errcap, "%s（%s）非法：必须是 JSON 数组", path, label);
            return CFG_VALID_ERR_JSON_ARRAY;
        }
        if (cfg_field_is_tcp_rules(f)) {
            int rc = cfg_validate_tcp_rules_array(v, path, err, errcap);
            if (rc != CFG_VALID_OK) return rc;
        }
        return CFG_VALID_OK;
    }

    if (f->type == CFG_T_CREDS) {
        cJSON *it = NULL;
        if (!cJSON_IsArray(v)) {
            cfg_err(err, errcap, "%s（%s）非法：需 [{username,password}] 数组", path, label);
            return CFG_VALID_ERR_CREDS;
        }
        cJSON_ArrayForEach(it, v) {
            cJSON *u, *pw;
            if (!cJSON_IsObject(it)) {
                cfg_err(err, errcap, "%s（%s）非法：数组项需对象", path, label);
                return CFG_VALID_ERR_CREDS;
            }
            u = cJSON_GetObjectItemCaseSensitive(it, "username");
            if (!u) u = cJSON_GetObjectItemCaseSensitive(it, "user");
            pw = cJSON_GetObjectItemCaseSensitive(it, "password");
            if (!pw) pw = cJSON_GetObjectItemCaseSensitive(it, "pass");
            if (!u || !cJSON_IsString(u) || !u->valuestring[0]) {
                cfg_err(err, errcap, "%s（%s）非法：缺少 username", path, label);
                return CFG_VALID_ERR_CREDS;
            }
            if (pw && !cJSON_IsString(pw)) {
                cfg_err(err, errcap, "%s（%s）非法：password 需字符串", path, label);
                return CFG_VALID_ERR_CREDS;
            }
        }
        return CFG_VALID_OK;
    }

    /* 字符串/密码/路径/枚举 */
    if (!cJSON_IsString(v)) {
        cfg_err(err, errcap, "%s（%s）非法：需字符串", path, label);
        return CFG_VALID_ERR_TYPE;
    } else {
        const char *s = v->valuestring ? v->valuestring : "";
        const char *p;
        size_t len;
        char tmp[256];
        cfg_trim_view(s, &p, &len);
        if (len >= sizeof(tmp)) {
            cfg_err(err, errcap, "%s（%s）非法：值过长", path, label);
            return CFG_VALID_ERR_TYPE;
        }
        memcpy(tmp, p, len);
        tmp[len] = '\0';
        if (f->flags & CFG_F_IPV4) {
            if (len > 0 && cfg_ascii_casecmp(tmp, "auto") != 0 && !cfg_is_ipv4_impl(tmp)) {
                cfg_err(err, errcap, "%s（%s）非法：需 IPv4 或空", path, label);
                return CFG_VALID_ERR_IPV4;
            }
        }
        if (f->flags & CFG_F_CIDR24) {
            if (len > 0 && !cfg_is_cidr24_impl(tmp)) {
                cfg_err(err, errcap, "%s（%s）非法：需 a.b.c.0/24 或空", path, label);
                return CFG_VALID_ERR_CIDR24;
            }
        }
        if (f->flags & CFG_F_NFS_ALIAS) {
            if (len == 0 || tmp[0] != '/' || len == 1) {
                cfg_err(err, errcap, "%s（%s）非法：需以 / 开头且不能只有 /", path, label);
                return CFG_VALID_ERR_TYPE;
            }
        }
        if (cfg_field_rejects_dotdot(f) && config_schema_path_has_dotdot(s)) {
            cfg_err(err, errcap, "%s（%s）非法：路径不得包含 .. 段", path, label);
            return CFG_VALID_ERR_TYPE;
        }
        if (f->type == CFG_T_ENUM ||
            (f->ui == CFG_UI_COMBO && f->options && f->options[0])) {
            if (!config_schema_option_has(f->options, tmp)) {
                char opts[256];
                cfg_options_display(f->options, opts, sizeof(opts));
                cfg_err(err, errcap, "%s（%s）非法：请从下拉选项 %s 中选择", path, label,
                        opts);
                return CFG_VALID_ERR_OPTION;
            }
        }
    }
    return CFG_VALID_OK;
}

static int cfg_validate_named_fields(const CfgSchemaGroup *g, cJSON *item,
                                     const char *path, char *err, size_t errcap) {
    size_t i;
    for (i = 0; i < CFG_FIELD_COUNT; ++i) {
        const CfgSchemaField *f = &kCfgSchemaFields[i];
        cJSON *v;
        char fpath[384];
        if (f->grp != g->id) continue;
        v = cJSON_GetObjectItemCaseSensitive(item, f->key);
        if (!v) continue;
        snprintf(fpath, sizeof(fpath), "%s.%s", path, f->key);
        {
            int rc = cfg_validate_node(f, v, fpath, err, errcap);
            if (rc != CFG_VALID_OK) return rc;
        }
    }
    return CFG_VALID_OK;
}

static int cfg_validate_group(const CfgSchemaGroup *g, cJSON *root,
                              char *err, size_t errcap) {
    cJSON *sec = cJSON_GetObjectItemCaseSensitive(root, g->section);
    if (!sec) return CFG_VALID_OK;

    if (g->gkind == CFG_GK_ROOT_ARRAY) {
        if (!cJSON_IsArray(sec)) {
            cfg_err(err, errcap, "%s 非法：需 JSON 数组", g->section);
            return CFG_VALID_ERR_STRUCT;
        }
        return CFG_VALID_OK;
    }

    if (g->gkind == CFG_GK_OBJECT) {
        size_t i;
        if (!cJSON_IsObject(sec)) {
            cfg_err(err, errcap, "%s 非法：需 JSON 对象", g->section);
            return CFG_VALID_ERR_STRUCT;
        }
        for (i = 0; i < CFG_FIELD_COUNT; ++i) {
            const CfgSchemaField *f = &kCfgSchemaFields[i];
            cJSON *v;
            char path[256];
            int rc;
            if (f->grp != g->id) continue;
            v = cJSON_GetObjectItemCaseSensitive(sec, f->key);
            if (!v) continue;
            snprintf(path, sizeof(path), "%s.%s", g->section, f->key);
            rc = cfg_validate_node(f, v, path, err, errcap);
            if (rc != CFG_VALID_OK) return rc;
        }
        return CFG_VALID_OK;
    }

    /* NAMED_MAP：v4 对象形态，兼容 v3 数组形态 */
    if (cJSON_IsObject(sec)) {
        cJSON *it = NULL;
        cJSON_ArrayForEach(it, sec) {
            const char *name = it->string ? it->string : "";
            char path[256];
            int rc;
            if (!name[0]) continue;
            if (!cJSON_IsObject(it)) {
                cfg_err(err, errcap, "%s.%s 非法：需 JSON 对象", g->section, name);
                return CFG_VALID_ERR_STRUCT;
            }
            snprintf(path, sizeof(path), "%s.%s", g->section, name);
            rc = cfg_validate_named_fields(g, it, path, err, errcap);
            if (rc != CFG_VALID_OK) return rc;
        }
        return CFG_VALID_OK;
    }
    if (cJSON_IsArray(sec)) {
        cJSON *it = NULL;
        int idx = 0;
        cJSON_ArrayForEach(it, sec) {
            const char *name = "";
            cJSON *nm;
            char path[256];
            int rc;
            if (!cJSON_IsObject(it)) {
                cfg_err(err, errcap, "%s[%d] 非法：需 JSON 对象", g->section, idx);
                return CFG_VALID_ERR_STRUCT;
            }
            nm = cJSON_GetObjectItemCaseSensitive(it, "name");
            if (cJSON_IsString(nm) && nm->valuestring && nm->valuestring[0])
                name = nm->valuestring;
            else
                name = "<array>";
            snprintf(path, sizeof(path), "%s[%d].%s", g->section, idx, name);
            rc = cfg_validate_named_fields(g, it, path, err, errcap);
            if (rc != CFG_VALID_OK) return rc;
            ++idx;
        }
        return CFG_VALID_OK;
    }
    cfg_err(err, errcap, "%s 非法：需 JSON 对象或数组", g->section);
    return CFG_VALID_ERR_STRUCT;
}

static const char *cfg_chan_item_name(cJSON *it) {
    cJSON *nm;
    if (!cJSON_IsObject(it)) return NULL;
    if (it->string && it->string[0]) return it->string;
    nm = cJSON_GetObjectItemCaseSensitive(it, "name");
    if (cJSON_IsString(nm) && nm->valuestring && nm->valuestring[0]) return nm->valuestring;
    return NULL;
}

static int cfg_section_has_name_except(cJSON *sec, const char *name, cJSON *skip) {
    cJSON *it;
    if (!sec || !name || !name[0]) return 0;
    if (cJSON_IsObject(sec) || cJSON_IsArray(sec)) {
        cJSON_ArrayForEach(it, sec) {
            const char *nm;
            if (it == skip) continue;
            nm = cfg_chan_item_name(it);
            if (nm && strcmp(nm, name) == 0) return 1;
        }
    }
    return 0;
}

/* boards 与 ssh 通道名全局唯一（含同段数组重名）。 */
static int cfg_validate_channel_names(cJSON *root, char *err, size_t errcap) {
    cJSON *boards = cJSON_GetObjectItemCaseSensitive(root, "boards");
    cJSON *ssh = cJSON_GetObjectItemCaseSensitive(root, "ssh");
    cJSON *it;
    if (boards && (cJSON_IsObject(boards) || cJSON_IsArray(boards))) {
        cJSON_ArrayForEach(it, boards) {
            const char *nm = cfg_chan_item_name(it);
            if (!nm) continue;
            if (cfg_section_has_name_except(boards, nm, it) ||
                cfg_section_has_name_except(ssh, nm, NULL)) {
                cfg_err(err, errcap, "通道名已存在：%s", nm);
                return CFG_VALID_ERR_STRUCT;
            }
        }
    }
    if (ssh && (cJSON_IsObject(ssh) || cJSON_IsArray(ssh))) {
        cJSON_ArrayForEach(it, ssh) {
            const char *nm = cfg_chan_item_name(it);
            if (!nm) continue;
            if (cfg_section_has_name_except(ssh, nm, it)) {
                cfg_err(err, errcap, "通道名已存在：%s", nm);
                return CFG_VALID_ERR_STRUCT;
            }
        }
    }
    return CFG_VALID_OK;
}

int config_schema_validate_config_json(const char *json_text, char *err, size_t errcap) {
    cJSON *root;
    size_t i;
    int rc = CFG_VALID_OK;
    if (err && errcap) err[0] = '\0';
    if (!json_text) {
        cfg_err(err, errcap, "配置内容为空");
        return CFG_VALID_ERR_JSON_PARSE;
    }
    root = cJSON_Parse(json_text);
    if (!root) {
        cfg_err(err, errcap, "JSON 解析失败：请检查括号/引号/逗号");
        return CFG_VALID_ERR_JSON_PARSE;
    }
    if (!cJSON_IsObject(root)) {
        cJSON_Delete(root);
        cfg_err(err, errcap, "配置根节点必须是 JSON 对象");
        return CFG_VALID_ERR_STRUCT;
    }
    for (i = 0; i < CFG_GROUP_COUNT; ++i) {
        rc = cfg_validate_group(&kCfgSchemaGroups[i], root, err, errcap);
        if (rc != CFG_VALID_OK) break;
    }
    if (rc == CFG_VALID_OK) rc = cfg_validate_tcp_cross(root, err, errcap);
    if (rc == CFG_VALID_OK) rc = cfg_validate_channel_names(root, err, errcap);
    cJSON_Delete(root);
    return rc;
}