package safelinece

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Parser OpenAPI 解析器
type Parser struct {
	cli *CLIExtensions
}

// NewParser 创建解析器
func NewParser() *Parser {
	return &Parser{}
}

// GenerateCommands 生成 Cobra 命令
func (p *Parser) GenerateCommands(api *OpenAPI) ([]*cobra.Command, error) {
	// 使用 API 中的扩展配置
	if api.XCLI != nil {
		p.cli = api.XCLI
	}

	tagCommands := make(map[string]*cobra.Command)

	for path, pathItem := range api.Paths {
		operations := []struct {
			method    string
			operation *Operation
		}{
			{"GET", pathItem.Get},
			{"POST", pathItem.Post},
			{"PUT", pathItem.Put},
			{"DELETE", pathItem.Delete},
		}

		for _, op := range operations {
			if op.operation == nil {
				continue
			}

			tag := "default"
			if len(op.operation.Tags) > 0 {
				tag = op.operation.Tags[0]
			}

			// 解析嵌套命令 (如 "log/attack" -> parent="log", child="attack")
			parentTag, childTag := parseNestedTag(tag)

			// 确保父命令存在
			if _, exists := tagCommands[parentTag]; !exists {
				short := p.getTagDescription(parentTag)
				tagCommands[parentTag] = &cobra.Command{
					Use:   parentTag,
					Short: short,
				}
			}

			// 如果是嵌套命令，确保子命令存在
			targetCmd := tagCommands[parentTag]
			if childTag != "" {
				targetCmd = p.getOrCreateChildCommand(tagCommands[parentTag], childTag)
			}

			cmd := p.createOperationCommand(op.method, path, op.operation, api.BasePath)
			targetCmd.AddCommand(cmd)
		}
	}

	var commands []*cobra.Command
	for _, cmd := range tagCommands {
		commands = append(commands, cmd)
	}

	return commands, nil
}

// parseNestedTag 解析嵌套 tag (如 "log/attack" -> "log", "attack")
func parseNestedTag(tag string) (parent, child string) {
	parts := strings.SplitN(tag, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return parts[0], ""
}

// getTagDescription 获取 tag 描述
func (p *Parser) getTagDescription(tag string) string {
	if p.cli != nil && p.cli.Tags != nil {
		if desc, ok := p.cli.Tags[tag]; ok {
			return desc
		}
	}
	return fmt.Sprintf("%s commands", tag)
}

// getChildDescription 获取子命令描述
func (p *Parser) getChildDescription(parent, child string) string {
	key := parent + "/" + child
	if p.cli != nil && p.cli.Children != nil {
		if desc, ok := p.cli.Children[key]; ok {
			return desc
		}
	}
	return fmt.Sprintf("%s %s commands", parent, child)
}

// getParamDescription 获取参数描述
func (p *Parser) getParamDescription(name string) string {
	if p.cli != nil && p.cli.Params != nil {
		if desc, ok := p.cli.Params[name]; ok {
			return desc
		}
	}
	return ""
}

// getOrCreateChildCommand 获取或创建子命令
func (p *Parser) getOrCreateChildCommand(parent *cobra.Command, childName string) *cobra.Command {
	for _, cmd := range parent.Commands() {
		if cmd.Use == childName {
			return cmd
		}
	}

	child := &cobra.Command{
		Use:   childName,
		Short: p.getChildDescription(parent.Use, childName),
	}
	parent.AddCommand(child)
	return child
}

func (p *Parser) createOperationCommand(method, path string, op *Operation, basePath string) *cobra.Command {
	opName := operationName(method, path)

	// 优先使用 x-cli-summary，其次使用默认 summary
	short := op.XCLISummary
	if short == "" {
		short = op.Summary
	}

	cmd := &cobra.Command{
		Use:   opName,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			return p.executeCommand(cmd, method, path, basePath, op.Parameters)
		},
	}

	// 添加参数 flags
	for _, param := range op.Parameters {
		p.addFlag(cmd, param)
	}

	// 为 list 命令添加分页参数
	if opName == "list" {
		if cmd.Flags().Lookup("page") == nil {
			cmd.Flags().Int("page", 1, "页码")
		}
		if cmd.Flags().Lookup("size") == nil {
			cmd.Flags().Int("size", 20, "每页数量")
		}
	}

	return cmd
}

func (p *Parser) executeCommand(cmd *cobra.Command, method, path string, basePath string, params []Parameter) error {
	ctx := context.Background()

	// 构建 URL
	apiPath := basePath + path

	// 收集参数
	query := url.Values{}
	var body any
	pathParams := make(map[string]string)

	for _, param := range params {
		flagName := paramFlagName(param.Name)

		switch param.In {
		case "path":
			val, err := pathFlagValue(cmd, flagName, param.Type)
			if err != nil {
				return err
			}
			if val == "" {
				return fmt.Errorf("--%s is required", flagName)
			}
			pathParams[param.Name] = val
		case "query":
			val, ok, err := queryFlagValue(cmd, flagName, param.Type)
			if err != nil {
				return err
			}
			if ok {
				query.Set(param.Name, val)
			}
		case "body":
			val, err := cmd.Flags().GetString(flagName)
			if err != nil {
				return fmt.Errorf("read --%s: %w", flagName, err)
			}
			if strings.TrimSpace(val) == "" {
				if param.Required {
					return fmt.Errorf("--%s is required", flagName)
				}
				continue
			}
			next, err := decodeBodyParam(flagName, param, val)
			if err != nil {
				return err
			}
			body, err = assignBodyParam(body, param, next)
			if err != nil {
				return err
			}
		case "formData":
			val, err := cmd.Flags().GetString(flagName)
			if err != nil || val == "" {
				continue
			}
			next, err := assignBodyParam(body, param, val)
			if err != nil {
				return err
			}
			body = next
		}
	}

	// 替换路径参数。社区版同时使用 {id} 和 :id。
	for name, val := range pathParams {
		apiPath = replacePathParam(apiPath, name, val)
	}

	// 添加分页参数
	if page, err := cmd.Flags().GetInt("page"); err == nil && page > 0 {
		query.Set("page", fmt.Sprintf("%d", page))
	}
	if size, err := cmd.Flags().GetInt("size"); err == nil && size > 0 {
		query.Set("page_size", fmt.Sprintf("%d", size))
	}

	// 运行时获取 client（确保使用已加载的配置）
	client := getClient(cmd)

	// 执行请求
	var result interface{}
	var err error

	switch method {
	case "GET":
		err = client.Get(ctx, apiPath, query, &result)
		err = fallbackAuditLog(ctx, client, apiPath, query, &result, err)
	case "POST":
		err = client.Post(ctx, apiPath, body, &result)
	case "PUT":
		err = client.Put(ctx, apiPath, body, &result)
	case "DELETE":
		err = client.Do(ctx, "DELETE", apiPath, body, &result)
	}

	if err != nil {
		return err
	}
	if dryRun {
		return nil
	}

	// 运行时获取 renderer（确保使用正确的输出格式）
	renderer := getRenderer(cmd)
	return renderer.Render(result)
}

func operationName(method, path string) string {
	// 特殊路径处理 - cert 相关
	switch {
	case strings.HasSuffix(path, "/system") && method == "GET":
		return "info"
	case strings.HasSuffix(path, "/system") && method == "PUT":
		return "update"
	case strings.HasSuffix(path, "/system/authorize") && method == "GET":
		return "get"
	case strings.HasSuffix(path, "/system/authorize") && method == "DELETE":
		return "delete"
	case method == "POST" && strings.HasSuffix(path, "/cert") && !strings.HasSuffix(path, "/open/cert"):
		return "upload"
	}

	// switch 相关处理
	if strings.Contains(path, "/switch") {
		// policy/switch 直接返回 switch
		if strings.Contains(path, "/policy/switch") {
			return "switch"
		}
		// skynet/rule/switch 返回 get/set
		switch method {
		case "GET":
			return "get"
		case "PUT":
			return "set"
		}
	}

	// 其他特殊路径处理
	switch {
	case strings.Contains(path, "/detail"):
		return "get"
	case strings.Contains(path, "/append"):
		return "append"
	case strings.Contains(path, "/qps"):
		return "qps"
	case strings.Contains(path, "/advance/access") && !strings.Contains(path, "/trend"):
		return "access"
	case strings.Contains(path, "/advance/attack") || strings.Contains(path, "/advance/intercept"):
		return "attack"
	case strings.Contains(path, "/trend/access"):
		return "access"
	case strings.Contains(path, "/trend/intercept"):
		return "intercept"
	case strings.Contains(path, "/global/mode"):
		if method == "GET" {
			return "get"
		}
		return "update"
	}

	// 默认根据 HTTP method 判断
	switch method {
	case "GET":
		if strings.Contains(path, "{id}") || strings.Contains(path, ":id") {
			return "get"
		}
		return "list"
	case "POST":
		return "create"
	case "PUT":
		return "update"
	case "DELETE":
		return "delete"
	}
	return strings.ToLower(method)
}

// 全局 flag 名称，避免与 API 参数冲突
var globalFlags = map[string]bool{
	"url":     true,
	"api-key": true,
	"output":  true,
	"verbose": true,
	"dry-run": true,
	"page":    true, // 分页参数由代码自动添加
	"size":    true,
}

// paramFlagName 获取参数对应的 flag 名称，避免与全局 flag 冲突
func paramFlagName(paramName string) string {
	// 如果与全局 flag 冲突，添加前缀
	if globalFlags[paramName] {
		return "query-" + paramName
	}
	return paramName
}

func (p *Parser) addFlag(cmd *cobra.Command, param Parameter) {
	// 跳过与全局 flag 冲突的参数（使用不同的 flag 名称）
	flagName := paramFlagName(param.Name)

	// 优先级：x-cli-description > x-cli.params > 默认 description
	desc := param.XCLIDescription
	if desc == "" {
		desc = p.getParamDescription(param.Name)
	}
	if desc == "" {
		desc = param.Description
	}
	if param.In == "body" && param.Schema != nil && (desc == "" || desc == "request params") {
		desc = "JSON 请求体，字段位于顶层，不会再包进参数名"
	}

	switch param.Type {
	case "integer":
		cmd.Flags().Int(flagName, 0, desc)
	case "boolean":
		cmd.Flags().Bool(flagName, false, desc)
	default:
		cmd.Flags().String(flagName, "", desc)
	}

	if param.Required {
		cmd.MarkFlagRequired(flagName)
	}
}

func pathFlagValue(cmd *cobra.Command, flagName, typ string) (string, error) {
	switch typ {
	case "integer":
		n, err := cmd.Flags().GetInt(flagName)
		if err != nil {
			return "", fmt.Errorf("read --%s: %w", flagName, err)
		}
		if n <= 0 {
			return "", nil
		}
		return strconv.Itoa(n), nil
	case "boolean":
		on, err := cmd.Flags().GetBool(flagName)
		if err != nil {
			return "", fmt.Errorf("read --%s: %w", flagName, err)
		}
		if !on {
			return "", nil
		}
		return "true", nil
	default:
		val, err := cmd.Flags().GetString(flagName)
		if err != nil {
			return "", fmt.Errorf("read --%s: %w", flagName, err)
		}
		return val, nil
	}
}

func decodeBodyParam(flagName string, param Parameter, val string) (any, error) {
	if param.Schema == nil {
		return val, nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(val), &parsed); err != nil {
		return nil, fmt.Errorf("invalid JSON for --%s: %w", flagName, err)
	}
	return parsed, nil
}

func assignBodyParam(body any, param Parameter, value any) (any, error) {
	if param.In == "body" && param.Schema != nil {
		if body != nil {
			return nil, fmt.Errorf("multiple body parameters are not supported")
		}
		return value, nil
	}
	fields, ok := body.(map[string]interface{})
	if body == nil {
		fields = map[string]interface{}{}
		ok = true
	}
	if !ok {
		return nil, fmt.Errorf("multiple body parameters are not supported")
	}
	fields[param.Name] = value
	return fields, nil
}

func queryFlagValue(cmd *cobra.Command, flagName, typ string) (string, bool, error) {
	flag := cmd.Flags().Lookup(flagName)
	if flag == nil || !flag.Changed {
		return "", false, nil
	}
	switch typ {
	case "integer":
		n, err := cmd.Flags().GetInt(flagName)
		if err != nil {
			return "", false, fmt.Errorf("read --%s: %w", flagName, err)
		}
		return strconv.Itoa(n), true, nil
	case "boolean":
		on, err := cmd.Flags().GetBool(flagName)
		if err != nil {
			return "", false, fmt.Errorf("read --%s: %w", flagName, err)
		}
		return strconv.FormatBool(on), true, nil
	default:
		val, err := cmd.Flags().GetString(flagName)
		if err != nil {
			return "", false, fmt.Errorf("read --%s: %w", flagName, err)
		}
		if val == "" {
			return "", false, nil
		}
		return val, true, nil
	}
}

func replacePathParam(path, name, val string) string {
	path = strings.ReplaceAll(path, "{"+name+"}", val)
	token := ":" + name
	var b strings.Builder
	for i := 0; i < len(path); {
		if strings.HasPrefix(path[i:], token) {
			end := i + len(token)
			if end == len(path) || path[end] == '/' {
				b.WriteString(val)
				i = end
				continue
			}
		}
		b.WriteByte(path[i])
		i++
	}
	return b.String()
}

func fallbackAuditLog(ctx context.Context, client *Client, apiPath string, query url.Values, result any, err error) error {
	if err == nil || !strings.HasSuffix(apiPath, "/open/audit_log") {
		return err
	}
	cliErr, ok := err.(*CLIError)
	if !ok || cliErr.StatusCode != http.StatusNotFound {
		return err
	}
	legacy := strings.TrimSuffix(apiPath, "/open/audit_log") + "/business/audit_log"
	return client.Get(ctx, legacy, query, result)
}
