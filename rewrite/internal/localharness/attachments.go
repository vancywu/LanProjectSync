package localharness

import (
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"

	"lanprojectsync/internal/taijiweb"
)

const (
	maxTurnAttachments     = 5
	maxTurnAttachmentBytes = 8 << 20
)

func turnAttachmentSize(files []taijiweb.File) (int, int) {
	total := 0
	for _, file := range files {
		_, data, _ := strings.Cut(file.Data, ",")
		total += base64.StdEncoding.DecodedLen(len(data)) - (len(data) - len(strings.TrimRight(data, "=")))
	}
	return len(files), total
}

func validateTurn(options taijiweb.TurnOptions, model taijiweb.Capabilities) ([]string, error) {
	if options.Effort != "" && !slices.Contains(model.ReasoningEfforts, options.Effort) || options.Thinking != nil && !model.Thinking && len(model.ReasoningEfforts) == 0 {
		return nil, errors.New("当前模型不支持所选思考设置")
	}
	if len(options.Files) > maxTurnAttachments || (len(options.Files) > 0 && !model.AnyFile && !model.ImageInput) {
		return nil, errors.New("当前模型不支持这些附件，每条消息最多添加 5 个")
	}
	var names []string
	total := 0
	for _, file := range options.Files {
		header, encoded, ok := strings.Cut(file.Data, ",")
		if !ok || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") || strings.TrimSpace(file.Name) == "" {
			return nil, errors.New("附件格式无效")
		}
		if total+base64.StdEncoding.DecodedLen(len(encoded)) > maxTurnAttachmentBytes+2 {
			return nil, errors.New("附件总大小最多 8 MiB")
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(data) == 0 {
			return nil, errors.New("附件格式无效")
		}
		if !model.AnyFile && !strings.HasPrefix(http.DetectContentType(data), "image/") {
			return nil, errors.New("当前模型仅支持图片附件")
		}
		total += len(data)
		if total > maxTurnAttachmentBytes {
			return nil, errors.New("附件总大小最多 8 MiB")
		}
		names = append(names, file.Name)
	}
	return names, nil
}
