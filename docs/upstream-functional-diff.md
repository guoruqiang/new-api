# new-api 当前分支与 upstream/main 的功能差异

这份清单记录本分支的二开功能，供同步上游、压缩提交和发布前核对。管理页面的路径均从系统设置进入。

| 功能 | 设置入口或使用场景 | 合并后要保留的行为 |
| --- | --- | --- |
| 注册与账号限制 | 身份验证 → 基本身份验证 | 邮箱子域匹配、用户名限制、微信仅限已绑定账号登录 |
| 新用户初始令牌 | 安全与限制 → 令牌限制 | 按分组和数量发放 API 令牌，每个新账号只发一次 |
| OAuth 授权服务器 | 身份验证 → OAuth 授权服务器 | 第三方客户端可通过本站登录，按授权范围读取用户信息、令牌和余额 |
| 充值自动切换分组 | 计费与支付 → 支付网关 → 分组切换 | 按累计金额切组，保留订阅优先级和手工分组 |
| 独立控制台地址 | 站点与品牌 → 系统信息 | 浏览器链接使用控制台域名，服务端接口继续使用后端地址 |
| 定制版本显示 | 侧栏、系统更新 | 版本号缺失时显示“定制版本” |
| Docker 发布与启动 | GitHub Actions、生产和开发镜像 | 发布自有镜像，启动前处理已退役的 MySQL 风控数据 |

**核对基准**　2027-01-01，以上游 `upstream/main` 的 `276da3bd2` 为基准。该版本已包含官方 `v1.0.0` 及其后的 3 个提交。仪表盘趋势、排行榜、输入令牌缓存率和 Electron 桌面端退役均来自上游。

## 1. 注册与账号限制

- **邮箱域名**　`/system-settings/auth/basic-auth` 中启用邮箱域名限制后，注册验证码发送与绑定邮箱共用[域名校验](../service/email_binding.go)。白名单填入 `edu.cn` 时，`edu.cn` 和 `mail.school.edu.cn` 都能匹配，`fakeedu.cn` 不匹配。[注册页](../web/src/features/auth/sign-up/components/sign-up-form.tsx)显示教育邮箱提示，实际范围取决于白名单。
- **用户名**　[创建用户](../model/user.go)时只允许英文字母、数字、下划线和中划线，规则为 `^[a-zA-Z0-9_-]+$`。不批量改写存量用户名。
- **微信登录**　[未绑定的微信身份](../controller/wechat.go)不会自动创建用户。用户需先注册或登录已有账号，再绑定微信。

## 2. 新用户初始 API 令牌

Root 管理员可在 `/system-settings/security/token-limits` 的“新用户初始令牌”中开关自动创建，用表格或 JSON 设置每个分组的数量。通过 `PUT /api/option/token_limits` 一起保存 `token_setting.initial_tokens` 和 `token_setting.max_user_tokens`。

| 场景 | 发放规则 |
| --- | --- |
| 密码注册、内置或自定义 OAuth 首次注册、管理员创建普通用户 | 创建账号时按规则发放，生成或写入令牌失败时回滚账号创建 |
| 已有用户登录、绑定第三方账号、创建管理员 | 不发放初始令牌，修改规则也不会给老用户补发 |
| 分组选择 | 空字符串表示跟随用户，`auto` 表示自动分组，也可指定可用分组。发放时已失去权限的分组会被跳过 |
| 数量和额度 | 每组一条规则，数量为正整数。启用时总数不能超过每用户上限。初始令牌默认永不过期、无独立额度上限，允许查询用户额度 |
| 首次保存前后 | 未保存时沿用 `GENERATE_DEFAULT_TOKEN` 和默认自动分组设置。显式保存后以控制台为准，关闭后重启也保持关闭 |

例如，在默认用户可用自动分组且每用户上限至少为 3 时，下面的配置为每位新建的普通用户创建一枚跟随用户分组的令牌和两枚自动分组令牌。

```json
{
  "enabled": true,
  "rules": [
    { "group": "", "count": 1 },
    { "group": "auto", "count": 2 }
  ]
}
```

相关实现见[发放逻辑](../controller/initial_tokens.go)、[配置校验](../setting/operation_setting/token_setting.go)、[设置界面](../web/src/features/system-settings/request-limits/token-limit-section.tsx)和[账号创建回归测试](../controller/auth_flow_test.go)。

## 3. OAuth2 / OIDC 授权服务器

在 `/system-settings/auth/oauth-server` 配置本站作为授权服务器，供 Cherry Studio 等第三方客户端登录。当前支持配置一个客户端和多个回调 URI，默认启用 Cherry Studio 公共客户端。授权请求的回调 URI 必须与登记值完整匹配。省略权限范围时默认申请 `openid profile email`，仍受客户端允许范围限制。

| 入口 | 用途和权限 |
| --- | --- |
| `GET /oauth2/auth`、`POST /api/oauth2/auth` | 前端授权页面复用已登录的控制台会话申请授权码，并跳转到已登记的回调地址。个人访问令牌不能代替登录会话 |
| `POST /oauth2/token`、`POST /oauth2/revoke` | 用授权码换取令牌、刷新令牌或撤销令牌。公共客户端和启用强制 PKCE 的客户端须使用 S256。申请 `offline_access` 才签发刷新令牌 |
| `GET /.well-known/openid-configuration`、`GET /oauth2/jwks` | 提供 OIDC 服务发现和 ID Token 签名公钥 |
| `GET /oauth2/userinfo` | 需要 `openid`，按 `profile` 和 `email` 权限返回相应字段 |
| `GET /api/v1/oauth/tokens` | 需要 `tokens:read`，按新到旧返回最多 20 枚可用 API 令牌的**完整密钥** |
| `GET /api/v1/oauth/balance` | 需要 `balance:read`，返回可用额度和已用额度 |
| `GET /models` | 为兼容客户端提供 OpenAI 格式模型列表，使用普通 API 令牌鉴权 |

**浏览器跨域访问**　仅为令牌列表配置专用的 `OPTIONS` 预检和 `GET` 跨域响应。来源须匹配已登记 HTTP(S) 回调地址的协议、主机和端口。自定义协议回调不会授权网页来源。实际读取仍需验证 OAuth 访问令牌和权限。

[授权服务](../service/oauth2.go)与[数据模型](../model/oauth2.go)以摘要形式保存 OAuth 授权码、访问令牌和刷新令牌。相关入口见[授权路由](../router/oauth-router.go)、[资源接口](../router/api-router.go)、[跨域处理](../middleware/oauth2.go)、[客户端配置](../setting/system_setting/oauth_server.go)和[管理页面](../web/src/features/system-settings/auth/oauth-server-section.tsx)。

## 4. 充值自动切换分组与订阅

Root 管理员在 `/system-settings/billing/payment` 的“分组切换”中设置基础分组、累计美元门槛和目标分组。默认关闭，基础分组默认为 `default`。启用时至少配置一条规则，门槛必须为正数且不能重复，所选分组必须存在。通过 `PUT /api/option/payment_auto_switch_group` 保存，保存时不会批量改动已有用户。

### 何时切组

- Epay、Stripe、Creem、Waffo、Waffo Pancake 普通充值或管理员补单成功时，在入账事务内判断分组，提交后刷新缓存。Epay 沿用上游完成时间和重复回调处理。
- 充值规则只作用于基础分组和目标分组中的用户，不覆盖范围外的手工分组。取累计金额已达到的最高门槛，没有命中就保持原组。
- 有效订阅的升级分组优先。订阅到期、取消或删除时，如果还有有效的升级订阅就保留当前组。否则优先使用明确配置的降级组。没有指定降级组且用户仍在原升级组时，按订阅前的分组恢复。若原组在充值切组范围内，再按累计金额重算。

### 哪些金额计入累计值

可统计全部成功记录，或仅计入完成时间达到统计起点的记录。开启“仅统计新增充值”时，系统将起点设为启用时间的下一秒。保持启用并编辑规则时，起点不变。各渠道按下表折算后，以十进制累加并比较门槛。

| 付款来源 | 累计口径 |
| --- | --- |
| Stripe | 按 `money` 累计，包含成功的 Stripe 订阅付款。购买订阅本身不会触发普通充值切组 |
| Creem | 按 `amount / QuotaPerUnit` 折算 |
| 其他普通充值 | 优先使用 `fractional_units`，缺失时使用 `amount` |

例如，10 USD 对应 A 组，50 USD 对应 B 组。基础组用户两次普通充值分别计入 20 和 30 USD，且没有优先订阅时，第一次进入 A 组，第二次正好达到 50 USD，进入 B 组。

相关实现见[分组策略](../model/payment_group_policy.go)、[充值入账](../model/topup.go)、[订阅恢复](../model/subscription.go)、[设置校验](../controller/option.go)和[支付网关界面](../web/src/features/system-settings/integrations/payment-settings-section.tsx)。[数据库时间查询](../model/db_time.go)在事务中复用当前连接，避免单连接池等待。

## 5. 控制台地址和版本显示

在 `/system-settings/site/system-info` 中设置 `ConsoleAddress`，可将控制台和 API 放在不同域名。填写 HTTPS 源站地址，本地开发也可使用 HTTP 回环地址。不能附加子路径、查询参数或片段。

| 链接 | 配置控制台地址后 | 控制台地址留空时 |
| --- | --- | --- |
| 密码重置邮件、支付返回页、余额提醒中的钱包链接 | 使用控制台地址 | 使用 `ServerAddress` |
| 钱包邀请注册链接 | 使用控制台地址 | 使用当前浏览器所在站点 |
| OIDC 服务发现中的授权页面 | 使用控制台地址 | 使用签发方地址 |
| OIDC 令牌、撤销、用户信息和公钥接口 | 使用签发方地址 | 使用签发方地址 |

[地址校验](../setting/system_setting/console_address.go)、[邀请链接](../web/src/features/wallet/lib/affiliate.ts)和[控制台地址测试](../controller/console_address_test.go)覆盖上述分工。

[侧栏品牌区](../web/src/components/layout/components/system-brand.tsx)和[系统更新界面](../web/src/features/system-update/system-update-action.tsx)在缺少可展示的版本号时显示“定制版本”。正常版本号仍按原值显示。

## 6. Docker 发布与历史数据清理

- [镜像发布工作流](../.github/workflows/docker-build.yml)由符合规则的标签推送或手动指定标签触发，排除含 `-alpha` 的推送标签。发布到 `ag471782517/new-api`，同时更新版本标签和 `latest`。单独推送 `main` 不触发这份工作流。
- [生产镜像](../Dockerfile)和[开发镜像](../Dockerfile.dev)都通过[启动脚本](../scripts/docker-entrypoint.sh)先运行旧版风控清理，再启动服务。**在 MySQL 中会删除清单内的旧风控表、相关任务、任务锁和权限记录**。清理失败会阻止服务启动。SQLite 和 PostgreSQL 跳过此步骤。具体删除范围见[清理程序](../scripts/cleanup-custom-risk/main.go)。

## 后续合并检查清单

- [ ] 用 `git diff --stat upstream/main...HEAD` 核对共同基点以来的二开文件。继续使用上游单前端 `web/`，不恢复已退役的 Classic 前端。保留上游的登录会话、外部 OAuth 登录源、Passkey 和法律条款展示流程。
- [ ] 验证邮箱白名单的域名边界、微信未绑定时的拒绝路径，以及密码、OAuth 和管理员创建账号时的令牌数量。重复登录不增发，令牌写入失败不留下半成品账号。
- [ ] 验证 OAuth 回调、PKCE、令牌权限与跨域来源，确认只有已授权客户端能读取对应资源。测试记录不包含可用密钥。
- [ ] 验证分数充值恰好达到门槛、重复回调、Stripe 订阅付款累计、订阅结束恢复和手工分组保护。对应[策略测试](../model/payment_group_policy_test.go)和[入账测试](../model/payment_group_completion_test.go)。
- [ ] 分别设置和清空控制台地址，检查邀请、重置密码、支付返回和 OIDC 服务发现链接。确认版本号缺失时的显示和七种语言的文案。
- [ ] 运行受影响的后端测试、前端测试、类型检查、Lint 和生产构建。涉及数据库行为时在独立的 SQLite、MySQL 和 PostgreSQL 实例上验证。涉及迁移时覆盖新库、旧库升级和重复启动。
- [ ] 核对镜像发布目标和启动脚本。涉及已退役风控数据时，只在可丢弃的数据库副本上验证清理范围。
