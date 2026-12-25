package handler

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go-backend/internal/http/response"
	"go-backend/internal/store/model"
	"go-backend/internal/store/repo"
)

func (h *Handler) nodeCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}
	var req map[string]interface{}
	if err := decodeJSON(r.Body, &req); err != nil {
		response.WriteJSON(w, response.ErrDefault("请求参数错误"))
		return
	}
	notifyEvents, err := nodeNotifyEventsFromRequest(req)
	if err != nil {
		response.WriteJSON(w, response.ErrDefault(err.Error()))
		return
	}
	if _, err := nodeProfileUpdates(req); err != nil {
		response.WriteJSON(w, response.ErrDefault(err.Error()))
		return
	}
	name := asString(req["name"])
	serverIP := asString(req["serverIp"])
	if name == "" || serverIP == "" {
		response.WriteJSON(w, response.ErrDefault("服务器名称和地址不能为空"))
		return
	}
	if err := IsValidNodeAddress(serverIP); err != nil {
		response.WriteJSON(w, response.ErrDefault(err.Error()))
		return
	}

	now := time.Now().UnixMilli()
	inx := h.repo.NextIndex("node")
	forwardMode := defaultNodeForwardMode(asString(req["forwardMode"]))
	status := 0
	if forwardMode == "nftables" {
		status = 1
	}
	if err := h.repo.CreateNode(
		name,
		randomToken(16),
		serverIP,
		nullableText(asString(req["serverIpV4"])),
		nullableText(asString(req["serverIpV6"])),
		defaultString(asString(req["port"]), "1000-65535"),
		nullableText(asString(req["interfaceName"])),
		nullableText(""),
		nullableText(strings.TrimSpace(asString(req["remark"]))),
		nullableUnixMilli(asInt64(req["expiryTime"], 0)),
		nullableText(normalizeNodeRenewalCycle(asString(req["renewalCycle"]))),
		asInt(req["http"], 0),
		asInt(req["tls"], 0),
		asInt(req["socks"], 0),
		now,
		status,
		defaultString(asString(req["tcpListenAddr"]), "[::]"),
		defaultString(asString(req["udpListenAddr"]), "[::]"),
		inx,
		asInt(req["isRemote"], 0),
		nullableText(asString(req["remoteUrl"])),
		nullableText(asString(req["remoteToken"])),
		nullableText(asString(req["remoteConfig"])),
		nullableText(asString(req["extraIPs"])),
		forwardMode,
		notifyEvents,
	); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	nodeID, err := h.findCreatedNodeID(name, serverIP)
	if err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	if err := h.persistNodeSSHConfig(nodeID, req, forwardMode, now, false); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	if err := h.applyNodeRegionRequest(nodeID, req); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	if err := h.applyNodeProfileRequest(nodeID, req); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	h.nudgeNodeRegions()
	response.WriteJSON(w, response.OKEmpty())
}

// applyNodeRegionRequest stores the "region" the admin chose ("" = detect).
// Requests without the field (older clients) leave it as it is.
func (h *Handler) applyNodeRegionRequest(nodeID int64, req map[string]interface{}) error {
	raw, ok := req["region"]
	if !ok {
		return nil
	}
	return h.repo.SetNodeRegion(nodeID, normalizeNodeRegion(asString(raw)))
}

func (h *Handler) nodeUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}
	var req map[string]interface{}
	if err := decodeJSON(r.Body, &req); err != nil {
		response.WriteJSON(w, response.ErrDefault("请求参数错误"))
		return
	}
	notifyEvents, err := nodeNotifyEventsFromRequest(req)
	if err != nil {
		response.WriteJSON(w, response.ErrDefault(err.Error()))
		return
	}
	if _, err := nodeProfileUpdates(req); err != nil {
		response.WriteJSON(w, response.ErrDefault(err.Error()))
		return
	}
	id := asInt64(req["id"], 0)
	if id <= 0 {
		response.WriteJSON(w, response.ErrDefault("服务器ID不能为空"))
		return
	}

	currentStatus, currentHTTP, currentTLS, currentSocks, err := h.repo.GetNodeStatusFields(id)
	if err != nil {
		if err == sql.ErrNoRows {
			response.WriteJSON(w, response.ErrDefault("服务器不存在"))
			return
		}
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}

	newHTTP := asInt(req["http"], currentHTTP)
	newTLS := asInt(req["tls"], currentTLS)
	newSocks := asInt(req["socks"], currentSocks)
	forwardMode := defaultNodeForwardMode(strings.TrimSpace(asString(req["forwardMode"])))
	currentForwardMode, err := h.repo.GetNodeForwardMode(id)
	if err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	serverIP := asString(req["serverIp"])
	if serverIP != "" {
		if err := IsValidNodeAddress(serverIP); err != nil {
			response.WriteJSON(w, response.ErrDefault(err.Error()))
			return
		}
	}
	usesNftablesRuntime := forwardMode == "nftables" || defaultNodeForwardMode(currentForwardMode) == "nftables"
	existingNode, _ := h.repo.GetNodeByID(id)
	isRemoteNode := existingNode != nil && existingNode.IsRemote == 1
	if !isRemoteNode && currentStatus == 1 && !usesNftablesRuntime && (newHTTP != currentHTTP || newTLS != currentTLS || newSocks != currentSocks) {
		if err := h.applyNodeProtocolChange(id, newHTTP, newTLS, newSocks); err != nil {
			response.WriteJSON(w, response.ErrDefault(err.Error()))
			return
		}
	}

	now := time.Now().UnixMilli()
	if err := h.repo.UpdateNode(id,
		asString(req["name"]),
		serverIP,
		nullableText(asString(req["serverIpV4"])),
		nullableText(asString(req["serverIpV6"])),
		defaultString(asString(req["port"]), "1000-65535"),
		nullableText(asString(req["interfaceName"])),
		nullableText(asString(req["extraIPs"])),
		nullableText(strings.TrimSpace(asString(req["remark"]))),
		nullableUnixMilli(asInt64(req["expiryTime"], 0)),
		nullableText(normalizeNodeRenewalCycle(asString(req["renewalCycle"]))),
		forwardMode,
		newHTTP,
		newTLS,
		newSocks,
		defaultString(asString(req["tcpListenAddr"]), "[::]"),
		defaultString(asString(req["udpListenAddr"]), "[::]"),
		now,
		notifyEvents,
	); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	if err := h.persistNodeSSHConfig(id, req, forwardMode, now, true); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	if err := h.applyNodeRegionRequest(id, req); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	if err := h.applyNodeProfileRequest(id, req); err != nil {
		response.WriteJSON(w, response.ErrDefault(err.Error()))
		return
	}
	h.nudgeNodeRegions()
	if forwardMode == "nftables" && currentStatus != 1 {
		if err := h.repo.UpdateNodeStatus(id, 1); err != nil {
			response.WriteJSON(w, response.Err(-2, err.Error()))
			return
		}
	}
	response.WriteJSON(w, response.OKEmpty())
}

func (h *Handler) findCreatedNodeID(name, serverIP string) (int64, error) {
	if h == nil || h.repo == nil {
		return 0, errors.New("handler not initialized")
	}
	nodes, err := h.repo.ListNodes()
	if err != nil {
		return 0, err
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		item := nodes[i]
		if asString(item["name"]) != name {
			continue
		}
		if asString(item["serverIp"]) != serverIP {
			continue
		}
		if nodeID := asInt64(item["id"], 0); nodeID > 0 {
			return nodeID, nil
		}
	}
	return 0, errors.New("服务器创建成功，但未能查询到服务器记录")
}

func (h *Handler) persistNodeSSHConfig(nodeID int64, req map[string]interface{}, forwardMode string, now int64, preserveSecrets bool) error {
	if h == nil || h.repo == nil {
		return errors.New("handler not initialized")
	}
	if nodeID <= 0 {
		return errors.New("服务器ID不能为空")
	}
	if forwardMode != "nftables" {
		return h.repo.DeleteNodeSSHConfig(nodeID)
	}
	cfgMap := asMap(req["sshConfig"])
	host := strings.TrimSpace(asString(cfgMap["host"]))
	if host == "" {
		host = strings.TrimSpace(asString(req["serverIp"]))
	}
	port := asInt(cfgMap["port"], 22)
	username := strings.TrimSpace(asString(cfgMap["username"]))
	authType := strings.TrimSpace(asString(cfgMap["authType"]))
	password := asString(cfgMap["password"])
	privateKey := asString(cfgMap["privateKey"])
	passphrase := asString(cfgMap["passphrase"])
	sudoMode := strings.TrimSpace(asString(cfgMap["sudoMode"]))

	if preserveSecrets {
		existing, err := h.repo.GetNodeSSHConfig(nodeID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if existing != nil {
			if host == "" {
				host = strings.TrimSpace(existing.Host)
			}
			if port <= 0 {
				port = existing.Port
			}
			if username == "" {
				username = strings.TrimSpace(existing.Username)
			}
			if authType == "" {
				authType = strings.TrimSpace(existing.AuthType)
			}
			if strings.TrimSpace(password) == "" && existing.Password.Valid {
				password = existing.Password.String
			}
			if strings.TrimSpace(privateKey) == "" && existing.PrivateKey.Valid {
				privateKey = existing.PrivateKey.String
			}
			if strings.TrimSpace(passphrase) == "" && existing.Passphrase.Valid {
				passphrase = existing.Passphrase.String
			}
			if sudoMode == "" {
				sudoMode = strings.TrimSpace(existing.SudoMode)
			}
		}
	}

	if host == "" || username == "" {
		return errors.New("nftables 服务器 SSH 配置不完整")
	}
	if port <= 0 || port > 65535 {
		return errors.New("nftables 服务器 SSH 端口无效")
	}

	authType = strings.ToLower(authType)
	switch authType {
	case "password":
		if strings.TrimSpace(password) == "" {
			return errors.New("nftables 服务器 SSH 密码不能为空")
		}
		privateKey = ""
	case "private_key", "":
		authType = "private_key"
		if strings.TrimSpace(privateKey) == "" {
			return errors.New("nftables 服务器 SSH 私钥不能为空")
		}
		password = ""
	default:
		return errors.New("nftables 服务器 SSH 认证方式无效")
	}

	switch strings.ToLower(sudoMode) {
	case "", "none":
		sudoMode = "none"
	case "sudo", "sudo_su":
	default:
		return errors.New("nftables 服务器 sudo 模式无效")
	}

	return h.repo.UpsertNodeSSHConfig(nodeID, repo.NftSSHConfigInput{
		Host:       host,
		Port:       port,
		Username:   username,
		AuthType:   authType,
		Password:   password,
		PrivateKey: privateKey,
		Passphrase: passphrase,
		SudoMode:   sudoMode,
	}, now)
}

func (h *Handler) nodeDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}
	var req map[string]interface{}
	if err := decodeJSON(r.Body, &req); err != nil {
		response.WriteJSON(w, response.ErrDefault("请求参数错误"))
		return
	}
	id := asInt64(req["id"], 0)
	if id <= 0 {
		response.WriteJSON(w, response.ErrDefault("id不能为空"))
		return
	}
	// Without the flag (older API clients) only the panel record is removed.
	result, err := h.deleteNode(id, asBool(req["uninstall"], false))
	if err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	response.WriteJSON(w, response.OK(result))
}

func (h *Handler) nodeInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}

	var req struct {
		ID         int64  `json:"id"`
		Channel    string `json:"channel"`
		Mode       string `json:"mode"`
		Privileged bool   `json:"privileged"`
	}
	if err := decodeJSON(r.Body, &req); err != nil {
		response.WriteJSON(w, response.ErrDefault("请求参数错误"))
		return
	}
	if req.ID <= 0 {
		response.WriteJSON(w, response.ErrDefault("参数错误"))
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	secret, err := h.repo.GetNodeSecret(req.ID)
	if err != nil {
		response.WriteJSON(w, response.ErrDefault("服务器不存在"))
		return
	}
	if strings.ContainsRune(secret, 0) {
		response.WriteJSON(w, response.ErrDefault("安装命令参数不能包含 NUL"))
		return
	}
	panelAddr, err := h.repo.GetViteConfigValue("ip")
	if err != nil {
		if err == sql.ErrNoRows {
			response.WriteJSON(w, response.ErrDefault("请先在设置 → 基本中填写并保存面板后端地址（IP:端口或域名:端口），再生成安装命令"))
			return
		}
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	if strings.ContainsRune(panelAddr, 0) {
		response.WriteJSON(w, response.ErrDefault("安装命令参数不能包含 NUL"))
		return
	}
	address := processServerAddress(panelAddr)
	if address == "" {
		response.WriteJSON(w, response.ErrDefault("请先在设置 → 基本中填写并保存面板后端地址（IP:端口或域名:端口），再生成安装命令"))
		return
	}

	channel := normalizeReleaseChannel(req.Channel)
	version, err := resolveLatestReleaseByChannel(channel)
	if err != nil {
		response.WriteJSON(w, response.Err(-2, fmt.Sprintf("获取最新%s失败: %v", releaseChannelLabel(channel), err)))
		return
	}
	enabled, proxyURL := h.getGithubProxyConfig()

	commands, err := makeNodeInstallCommands(version, address, secret, enabled, proxyURL)
	if err != nil {
		response.WriteJSON(w, response.ErrDefault(err.Error()))
		return
	}
	switch mode {
	case "docker":
		cmd := commands.Docker
		if req.Privileged {
			cmd = commands.DockerPrivileged
		}
		response.WriteJSON(w, response.OK(cmd))
	case "docker-compose":
		cmd := commands.DockerCompose
		if req.Privileged {
			cmd = commands.DockerComposePrivileged
		}
		response.WriteJSON(w, response.OK(cmd))
	case "all":
		response.WriteJSON(w, response.OK(commands))
	default:
		response.WriteJSON(w, response.OK(commands.Script))
	}
}

type nodeInstallCommands struct {
	Script                  string `json:"script"`
	Docker                  string `json:"docker"`
	DockerPrivileged        string `json:"dockerPrivileged"`
	DockerCompose           string `json:"dockerCompose"`
	DockerComposePrivileged string `json:"dockerComposePrivileged"`
}

// shellQuote represents one NUL-free argument as a POSIX shell word. Callers
// must reject NUL before quoting: neither shell variables nor argv can hold it.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func makeNodeInstallCommands(version, address, secret string, proxyEnabled bool, proxyURL string) (nodeInstallCommands, error) {
	for _, value := range []string{version, address, secret, proxyURL, githubRepo} {
		if strings.ContainsRune(value, 0) {
			return nodeInstallCommands{}, errors.New("安装命令参数不能包含 NUL")
		}
		// Compose YAML is UTF-8; escaping invalid bytes would alter their value.
		if !utf8.ValidString(value) {
			return nodeInstallCommands{}, errors.New("安装命令参数必须为有效 UTF-8")
		}
	}
	url := "https://github.com/" + githubRepo + "/releases/download/" + version + "/install.sh"
	proxyEnv := "PROXY_ENABLED=false"
	if proxyEnabled {
		url = proxyURL + "/" + url
		proxyEnv = "PROXY_ENABLED=true PROXY_URL=" + shellQuote(proxyURL)
	}
	script := fmt.Sprintf(`(umask 077; dir=$(mktemp -d /tmp/flyx-install.XXXXXXXX) || exit 1
trap 'rm -f -- "$dir/install.sh"; rmdir -- "$dir" 2>/dev/null || :' 0
curl -g -f -sS -L --connect-timeout 15 --max-time 120 --max-filesize 10485760 -o "$dir/install.sh" -- %s && [ "$(wc -c < "$dir/install.sh")" -le 10485760 ] && chmod 700 "$dir/install.sh" && %s VERSION=%s "$dir/install.sh" -a %s -s %s)`,
		shellQuote(url), proxyEnv, shellQuote(version), shellQuote(address), shellQuote(secret))
	return nodeInstallCommands{
		Script:                  script,
		Docker:                  dockerInstallCommand(version, address, secret, false),
		DockerPrivileged:        dockerInstallCommand(version, address, secret, true),
		DockerCompose:           dockerComposeInstallCommand(version, address, secret, false),
		DockerComposePrivileged: dockerComposeInstallCommand(version, address, secret, true),
	}, nil
}

// Fresh installs only. Failure to enumerate containers is not permission to replace one.
const freshAgentCheck = `set -eu
umask 077
names=$(docker ps -a --format '{{.Names}}')
for name in $names; do
 case "$name" in flyx-agent|flux_agent) echo '已有节点容器，停止安装' >&2; exit 1;; esac
done
for path in /etc/flyx-agent /etc/flux_agent /opt/docker/flyx-agent; do
 if [ -e "$path" ] || [ -L "$path" ]; then echo '已有节点配置，停止安装' >&2; exit 1; fi
done
`

func dockerInstallCommand(version, panelAddr, secret string, privileged bool) string {
	owner := strings.ToLower(strings.SplitN(githubRepo, "/", 2)[0])
	privilegedFlag := ""
	if privileged {
		privilegedFlag = " --privileged"
	}
	script := fmt.Sprintf(freshAgentCheck+`name=flyx-agent
data=/etc/flyx-agent
destination=/etc/flyx-agent
image=%s
docker pull "$image"
mkdir "$data"
docker run -d --name "$name" --restart unless-stopped --network host --cap-add NET_ADMIN%s \
  -v "$data:$destination" -e FLYX_AGENT_DATA_DIR="$destination" \
  -e FLYX_AGENT_ADDR=%s -e FLUX_AGENT_ADDR=%s \
  -e FLYX_AGENT_SECRET=%s -e FLUX_AGENT_SECRET=%s "$image"`,
		shellQuote("ghcr.io/"+owner+"/flyx-agent:"+version), privilegedFlag, shellQuote(panelAddr), shellQuote(panelAddr), shellQuote(secret), shellQuote(secret))
	return "sh -c " + shellQuote(script)
}

func dockerComposeInstallCommand(version, panelAddr, secret string, privileged bool) string {
	owner := strings.ToLower(strings.SplitN(githubRepo, "/", 2)[0])
	privilegedLine := ""
	if privileged {
		privilegedLine = "    privileged: true\n"
	}
	// Compose interpolates "$" in values; doubling it keeps the secret intact.
	value := func(v string) string { return strconv.Quote(strings.ReplaceAll(v, "$", "$$")) }
	return fmt.Sprintf("(\n"+freshAgentCheck+`mkdir -p /opt/docker
mkdir /opt/docker/flyx-agent
mkdir /etc/flyx-agent
(umask 077 && cat > /opt/docker/flyx-agent/docker-compose.yaml) <<'EOF'
services:
  flyx-agent:
    image: %s
    container_name: flyx-agent
    restart: unless-stopped
    network_mode: host
    cap_add:
      - NET_ADMIN
%s    volumes:
      - /etc/flyx-agent:/etc/flyx-agent
    environment:
      FLYX_AGENT_DATA_DIR: "/etc/flyx-agent"
      FLYX_AGENT_ADDR: %s
      FLUX_AGENT_ADDR: %s
      FLYX_AGENT_SECRET: %s
      FLUX_AGENT_SECRET: %s
EOF
chmod 600 /opt/docker/flyx-agent/docker-compose.yaml
docker compose -f /opt/docker/flyx-agent/docker-compose.yaml up -d --no-recreate
)`,
		value("ghcr.io/"+owner+"/flyx-agent:"+version), privilegedLine, value(panelAddr), value(panelAddr), value(secret), value(secret))
}

func (h *Handler) nodeUpdateOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}
	var req struct {
		Nodes []struct {
			ID  int64 `json:"id"`
			Inx int   `json:"inx"`
		} `json:"nodes"`
	}
	if err := decodeJSON(r.Body, &req); err != nil {
		response.WriteJSON(w, response.ErrDefault("请求参数错误"))
		return
	}
	for _, n := range req.Nodes {
		h.repo.UpdateNodeOrder(n.ID, n.Inx, time.Now().UnixMilli())
	}
	response.WriteJSON(w, response.OKEmpty())
}

func (h *Handler) nodeDismissExpiryReminder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}
	var req struct {
		ID int64 `json:"id"`
	}
	if err := decodeJSON(r.Body, &req); err != nil {
		response.WriteJSON(w, response.ErrDefault("请求参数错误"))
		return
	}
	if req.ID <= 0 {
		response.WriteJSON(w, response.ErrDefault("服务器ID不能为空"))
		return
	}
	if err := h.repo.UpdateNodeExpiryReminderDismissed(req.ID, 1); err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	response.WriteJSON(w, response.OKEmpty())
}

func (h *Handler) nodeBatchDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}
	var req map[string]interface{}
	if err := decodeJSON(r.Body, &req); err != nil {
		response.WriteJSON(w, response.ErrDefault("请求参数错误"))
		return
	}
	var ids []int64
	for _, x := range asAnySlice(req["ids"]) {
		if id := asInt64(x, 0); id > 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		response.WriteJSON(w, response.ErrDefault("ids不能为空"))
		return
	}
	uninstall := asBool(req["uninstall"], false)
	summary := nodeBatchDeleteResult{}
	for _, id := range ids {
		result, err := h.deleteNode(id, uninstall)
		if err != nil {
			summary.Failed++
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("服务器 %d：%v", id, err))
			continue
		}
		summary.add(result)
	}
	response.WriteJSON(w, response.OK(summary))
}

func (h *Handler) nodeCheckStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		response.WriteJSON(w, response.ErrDefault("请求失败"))
		return
	}
	items, err := h.repo.ListNodes()
	if err != nil {
		response.WriteJSON(w, response.Err(-2, err.Error()))
		return
	}
	for _, item := range items {
		item["notifyEvents"] = parseNodeNotifyEvents(asString(item["notifyEvents"]))
	}
	response.WriteJSON(w, response.OK(items))
}

func (h *Handler) deleteNodeByID(id int64) error {
	return h.repo.DeleteNodeCascade(id)
}

// Agent uninstall outcomes reported to the panel when a server is deleted.
const (
	nodeUninstallDone        = "done"        // the agent confirmed and is removing itself
	nodeUninstallPending     = "pending"     // offline: it uninstalls when it reconnects
	nodeUninstallUnsupported = "unsupported" // the agent is too old to uninstall itself
)

type nodeDeleteResult struct {
	Uninstall string   `json:"uninstall,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
}

type nodeBatchDeleteResult struct {
	Deleted     int      `json:"deleted"`
	Failed      int      `json:"failed"`
	Uninstalled int      `json:"uninstalled"`
	Pending     int      `json:"pending"`
	Unsupported int      `json:"unsupported"`
	Warnings    []string `json:"warnings,omitempty"`
}

func (s *nodeBatchDeleteResult) add(r nodeDeleteResult) {
	s.Deleted++
	switch r.Uninstall {
	case nodeUninstallDone:
		s.Uninstalled++
	case nodeUninstallPending:
		s.Pending++
	case nodeUninstallUnsupported:
		s.Unsupported++
	}
	s.Warnings = append(s.Warnings, r.Warnings...)
}

// Remote uninstall is deliberately disabled: a legacy agent may delete durable
// traffic data without a separate, verifiable authorization.
func (h *Handler) deleteNode(id int64, uninstall bool) (nodeDeleteResult, error) {
	if uninstall {
		return nodeDeleteResult{}, fmt.Errorf("远程 Agent 卸载已在面板禁用；服务器记录未删除。请先核对并保全流量数据及设备身份")
	}
	return nodeDeleteResult{}, h.deleteNodeByID(id)
}

// normalizeNodeRenewalCycle accepts "month", "quarter", "year" and "<n>m" /
// "<n>y"; "" for anything else (no cycle).
func normalizeNodeRenewalCycle(v string) string {
	return model.CanonicalRenewalCycle(model.RenewalCycleMonths(strings.ToLower(strings.TrimSpace(v))))
}

func defaultNodeForwardMode(mode string) string {
	switch strings.TrimSpace(strings.ToLower(mode)) {
	case "nftables":
		return "nftables"
	default:
		return "agent"
	}
}
