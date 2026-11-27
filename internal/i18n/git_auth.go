package i18n

// These entries are exact messages without format patterns; adding them during
// initialization keeps this feature's catalog together.
func init() {
	for english, chinese := range map[string]string{
		"GitHub authorization for background tasks: desktop Git credentials are not shared with the Windows service.":        "后台任务需要单独进行 GitHub 授权：桌面 Git 登录凭据不会自动供 Windows 服务使用。",
		"After configuring and starting the Windows service, authorize GitHub before using private repositories or pushing:": "配置并启动 Windows 服务后，使用私有仓库或推送前请先完成 GitHub 授权：",
		"If the service is disabled, start it from an administrator terminal first:":                                         "如果服务尚未启用，请先在管理员终端启动：",
		"GitHub authorization saved for Windows service tasks.\n":                                                            "已保存供 Windows 服务任务使用的 GitHub 授权。\n",
		"Selected GitHub account removed from the Windows service credential store.\n":                                       "已从 Windows 服务凭据库移除选定的 GitHub 账号。\n",
		"invalid GitHub username":                                                                                 "无效的 GitHub 用户名",
		"unsupported GitHub credential operation":                                                                 "不支持该 GitHub 凭据操作",
		"unsupported credential management request":                                                               "不支持该凭据管理请求",
		"listing GitHub accounts does not accept an account or force":                                             "列出 GitHub 账号时不可指定账号或强制操作",
		"removing a GitHub account requires its username":                                                         "移除 GitHub 账号时必须指定用户名",
		"Git Credential Manager is required for the existing service credential store":                            "读取现有服务凭据需要 Git Credential Manager",
		"No GitHub account is authorized in the Windows service credential store.\n":                              "Windows 服务凭据库中没有已授权的 GitHub 账号。\n",
		"service credential management is unavailable; start or update RemoteAgent":                               "服务凭据管理不可用；请启动或更新 RemoteAgent",
		"configure and start the Windows client first":                                                            "请先配置并启动 Windows 客户端",
		"Git authorization connection ended; check the service credential operation":                              "Git 授权连接已断开；请检查服务凭据操作",
		"Git authorization config does not match the installed Windows service":                                   "Git 授权指定的配置与已安装 Windows 服务不一致",
		"install the Remote Agent MSI and start its Windows service first":                                        "请先安装 Remote Agent MSI 并启动其 Windows 服务",
		"only the configured device user or an administrator may manage service Git authorization":                "只有已配置的设备属主或管理员可以管理后台 Git 授权",
		"another Git authorization operation is in progress":                                                      "另一个 Git 授权操作正在进行",
		"service Git authorization is only needed on Windows; authenticate Git as the client user on this system": "仅 Windows 服务需要此 Git 授权；请在当前系统以客户端运行用户完成普通 Git 登录",
		"GitHub login failed; check the authorization output and retry":                                           "GitHub 登录失败；请检查授权输出后重试",
		"GitHub status failed; check the authorization output and retry":                                          "GitHub 状态查询失败；请检查输出后重试",
		"GitHub logout failed; check the authorization output and retry":                                          "GitHub 退出登录失败；请检查输出后重试",
	} {
		messages[english] = chinese
	}
}
