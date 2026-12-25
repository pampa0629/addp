package service

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	commonquery "github.com/addp/common/query"
	"github.com/addp/develop/backend/internal/models"
)

const businessWindowContentKey = "business_window"

var qualifiedIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*){0,2}$`)

type businessWindowConfig struct {
	SourceParameter string
	TimeColumn      string
	StartParameter  string
	EndParameter    string
}

func parseBusinessWindowConfig(content map[string]interface{}) (*businessWindowConfig, error) {
	if content == nil {
		return nil, nil
	}
	raw, exists := content[businessWindowContentKey]
	if !exists || raw == nil {
		return nil, nil
	}
	values, ok := mapValue(raw)
	if !ok {
		return nil, fmt.Errorf("content.business_window 必须是对象")
	}
	allowed := map[string]struct{}{
		"source_parameter": {}, "time_column": {}, "start_parameter": {}, "end_parameter": {}, "boundary": {},
	}
	for key := range values {
		if _, ok := allowed[key]; !ok {
			return nil, fmt.Errorf("content.business_window 包含未知字段: %s", key)
		}
	}
	readString := func(key string) (string, error) {
		value, ok := values[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return "", fmt.Errorf("content.business_window.%s 必须是非空字符串", key)
		}
		return strings.TrimSpace(value), nil
	}
	source, err := readString("source_parameter")
	if err != nil {
		return nil, err
	}
	column, err := readString("time_column")
	if err != nil {
		return nil, err
	}
	start, err := readString("start_parameter")
	if err != nil {
		return nil, err
	}
	end, err := readString("end_parameter")
	if err != nil {
		return nil, err
	}
	boundary, err := readString("boundary")
	if err != nil {
		return nil, err
	}
	if boundary != "[start,end)" {
		return nil, fmt.Errorf("content.business_window.boundary 必须为 [start,end)")
	}
	for key, value := range map[string]string{"source_parameter": source, "start_parameter": start, "end_parameter": end} {
		if !commonquery.ValidName(value) {
			return nil, fmt.Errorf("content.business_window.%s 不是有效参数名", key)
		}
	}
	if start == end {
		return nil, fmt.Errorf("content.business_window 起止参数不能相同")
	}
	if !qualifiedIdentifierPattern.MatchString(column) {
		return nil, fmt.Errorf("content.business_window.time_column 必须是未加引号的字段标识符")
	}
	return &businessWindowConfig{SourceParameter: source, TimeColumn: column, StartParameter: start, EndParameter: end}, nil
}

func validateBusinessWindowDefinition(content map[string]interface{}, definitions []models.QueryParameterDefinition) error {
	config, err := parseBusinessWindowConfig(content)
	if err != nil || config == nil {
		return err
	}
	byName := make(map[string]models.QueryParameterDefinition, len(definitions))
	for _, definition := range definitions {
		byName[definition.Name] = definition
	}
	source, ok := byName[config.SourceParameter]
	if !ok || source.Type != "relation" {
		return fmt.Errorf("content.business_window.source_parameter 必须引用 relation 查询参数")
	}
	for _, name := range []string{config.StartParameter, config.EndParameter} {
		definition, ok := byName[name]
		if !ok || definition.Type != "timestamp" {
			return fmt.Errorf("content.business_window.%s 必须声明为 timestamp 查询参数", name)
		}
		if definition.Default != nil {
			return fmt.Errorf("content.business_window.%s 不允许设置默认值", name)
		}
	}
	query, _ := content["query"].(string)
	if strings.ToLower(strings.TrimSpace(contentString(content, "query_type"))) != "sql" {
		return fmt.Errorf("business_window 仅支持 SQL 查询")
	}
	if err := commonquery.RequireReadOnly(query); err != nil {
		return fmt.Errorf("business_window 查询必须是只读 SQL: %w", err)
	}
	references, err := commonquery.SQLReferences(query)
	if err != nil {
		return fmt.Errorf("business_window 查询参数引用无效: %w", err)
	}
	referenced := make(map[string]struct{}, len(references))
	for _, reference := range references {
		referenced[reference] = struct{}{}
	}
	for _, name := range []string{config.StartParameter, config.EndParameter} {
		if _, ok := referenced[name]; !ok {
			return fmt.Errorf("business_window 查询缺少参数引用: %s", name)
		}
	}
	if !businessWindowPredicatePattern(config).MatchString(query) {
		return fmt.Errorf("business_window 查询必须使用 %s >= :%s AND %s < :%s 的半开区间条件", config.TimeColumn, config.StartParameter, config.TimeColumn, config.EndParameter)
	}
	if sqlContainsKeyword(query, "OR") {
		return fmt.Errorf("business_window 查询不允许使用 OR 绕过时间窗口")
	}
	return nil
}

func sqlContainsKeyword(query, wanted string) bool {
	for index := 0; index < len(query); {
		switch query[index] {
		case '\'', '"', '`':
			quote := query[index]
			index++
			for index < len(query) {
				if query[index] == quote {
					if index+1 < len(query) && query[index+1] == quote {
						index += 2
						continue
					}
					index++
					break
				}
				index++
			}
			continue
		case '-':
			if index+1 < len(query) && query[index+1] == '-' {
				index += 2
				for index < len(query) && query[index] != '\n' {
					index++
				}
				continue
			}
		case '/':
			if index+1 < len(query) && query[index+1] == '*' {
				index += 2
				for index+1 < len(query) && !(query[index] == '*' && query[index+1] == '/') {
					index++
				}
				if index+1 < len(query) {
					index += 2
				}
				continue
			}
		}
		if isSQLIdentifierByte(query[index]) {
			start := index
			for index < len(query) && isSQLIdentifierByte(query[index]) {
				index++
			}
			if strings.EqualFold(query[start:index], wanted) {
				return true
			}
			continue
		}
		index++
	}
	return false
}

func isSQLIdentifierByte(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z' || value >= '0' && value <= '9' || value == '_'
}

func businessWindowPredicatePattern(config *businessWindowConfig) *regexp.Regexp {
	column := regexp.QuoteMeta(config.TimeColumn)
	start := regexp.QuoteMeta(config.StartParameter)
	end := regexp.QuoteMeta(config.EndParameter)
	return regexp.MustCompile(`(?is)(?:^|[\s(])` + column + `\s*>=\s*:` + start + `\s+AND\s+` + column + `\s*<\s*:` + end + `(?:$|[\s)])`)
}

func businessWindowParameters(content map[string]interface{}, batch *commonExecution.BusinessBatch) (map[string]interface{}, error) {
	config, err := parseBusinessWindowConfig(content)
	if err != nil || config == nil {
		return nil, err
	}
	window, err := commonExecution.BusinessWindowFromBatch(batch)
	if err != nil {
		return nil, fmt.Errorf("business_window 缺少有效业务批次")
	}
	return map[string]interface{}{config.StartParameter: window.Start, config.EndParameter: window.End}, nil
}

func releaseBusinessWindowParameters(content map[string]interface{}, batch *commonExecution.BusinessBatch, pinned bool) (map[string]interface{}, error) {
	config, err := parseBusinessWindowConfig(content)
	if err != nil || config == nil {
		return nil, err
	}
	if batch != nil {
		return businessWindowParameters(content, batch)
	}
	if pinned {
		return nil, fmt.Errorf("生产业务窗口缺少父执行批次")
	}
	// Release planning needs a type-correct value to run the same provider
	// preparation path. The values are removed from the plan digest below and
	// are replaced by the real batch only when a scheduled child is enqueued.
	return map[string]interface{}{
		config.StartParameter: time.Unix(0, 0).UTC(),
		config.EndParameter:   time.Unix(3600, 0).UTC(),
	}, nil
}

func stripBusinessWindowParameters(content map[string]interface{}, inputs map[string]interface{}) {
	config, err := parseBusinessWindowConfig(content)
	if err != nil || config == nil || inputs == nil {
		return
	}
	for _, key := range []string{"effective_parameters", "effective_inputs"} {
		values, ok := mapValue(inputs[key])
		if !ok {
			continue
		}
		delete(values, config.StartParameter)
		delete(values, config.EndParameter)
		inputs[key] = values
	}
}

func restoreBusinessWindowParameters(content map[string]interface{}, parameters map[string]interface{}, batchValue interface{}) error {
	config, err := parseBusinessWindowConfig(content)
	if err != nil || config == nil {
		return err
	}
	batch, err := commonExecution.DecodeBusinessBatch(batchValue)
	if err != nil {
		return fmt.Errorf("业务批次快照无效: %w", err)
	}
	values, err := businessWindowParameters(content, batch)
	if err != nil {
		return err
	}
	if parameters == nil {
		return fmt.Errorf("业务窗口参数容器为空")
	}
	for name, value := range values {
		parameters[name] = value
	}
	return nil
}

func businessWindowExecutionMetadata(execution *commonExecution.TaskExecution, content map[string]interface{}) commonModels.JSONMap {
	config, err := parseBusinessWindowConfig(content)
	if err != nil || config == nil {
		return nil
	}
	metadata := commonModels.JSONMap{
		"mode":             "business_window",
		"source_parameter": config.SourceParameter,
		"time_column":      config.TimeColumn,
		"start_parameter":  config.StartParameter,
		"end_parameter":    config.EndParameter,
		"boundary":         "[start,end)",
	}
	if execution == nil || execution.ExecutionConfig == nil {
		return metadata
	}
	batch, err := commonExecution.DecodeBusinessBatch(execution.ExecutionConfig["business_batch"])
	if err != nil || batch == nil {
		return metadata
	}
	metadata["batch_id"] = batch.ID
	metadata["start"] = batch.Start.UTC().Format(time.RFC3339Nano)
	metadata["end"] = batch.End.UTC().Format(time.RFC3339Nano)
	metadata["business_date"] = batch.Date
	return metadata
}

func contentString(content map[string]interface{}, key string) string {
	value, _ := content[key].(string)
	return value
}

func normalizeTimestampParameter(value interface{}) (interface{}, error) {
	switch typed := value.(type) {
	case time.Time:
		if typed.IsZero() {
			return nil, fmt.Errorf("必须是有效时间")
		}
		return typed.UTC(), nil
	case string:
		parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(typed))
		if err != nil || parsed.IsZero() {
			return nil, fmt.Errorf("必须是 RFC3339 时间")
		}
		return parsed.UTC(), nil
	default:
		return nil, fmt.Errorf("必须是 RFC3339 时间")
	}
}
