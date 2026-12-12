package localharness

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

func readTextWindow(ctx context.Context, reader *bufio.Reader, offset, limit int) (string, int, error) {
	var output strings.Builder
	last := 0
	for line := 1; ; line++ {
		if err := ctx.Err(); err != nil {
			return "", last, err
		}
		if _, err := reader.Peek(1); err != nil {
			if errors.Is(err, io.EOF) {
				return output.String(), last, nil
			}
			return "", last, err
		}
		if line >= offset && line-offset >= limit {
			fmt.Fprintf(&output, "...（继续读取请使用 offset=%d）\n", line)
			return output.String(), last, nil
		}
		var prefix string
		keep := 0
		if line >= offset {
			prefix = fmt.Sprintf("%4d | ", line)
			keep = maxReadBytes - output.Len() - len(prefix) - 1
			if keep <= 0 {
				fmt.Fprintf(&output, "...（继续读取请使用 offset=%d）\n", line)
				return output.String(), last, nil
			}
		}
		lineText, clipped, err := readLinePrefix(ctx, reader, keep)
		if err != nil {
			return "", last, err
		}
		if line >= offset {
			if clipped && line > offset {
				fmt.Fprintf(&output, "...（继续读取请使用 offset=%d）\n", line)
				return output.String(), last, nil
			}
			if line == 1 {
				lineText = strings.TrimPrefix(lineText, "\ufeff")
			}
			output.WriteString(prefix + lineText + "\n")
			if clipped {
				output.WriteString("...（该行过长，以上为行首片段）\n")
			}
		}
		last = line
	}
}

func readLinePrefix(ctx context.Context, reader *bufio.Reader, keep int) (string, bool, error) {
	var text strings.Builder
	clipped := false
	for {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		part, more, err := reader.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return strings.ToValidUTF8(text.String(), "�"), clipped, nil
			}
			return "", false, err
		}
		take := min(keep-text.Len(), len(part))
		_, _ = text.Write(part[:take])
		clipped = clipped || take != len(part)
		if !more {
			return strings.ToValidUTF8(text.String(), "�"), clipped, nil
		}
	}
}
