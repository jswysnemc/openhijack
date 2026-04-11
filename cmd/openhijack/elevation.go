package main

import (
	"fmt"
	"strings"
)

func parseElevateArgs(args []string) (configOverride string, forwarded []string, err error) {
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	forwarded = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--config":
			if i+1 >= len(args) || args[i+1] == "" {
				return "", nil, fmt.Errorf("缺少 --config 参数值")
			}
			configOverride = args[i+1]
			i++
		case strings.HasPrefix(arg, "--config="):
			configOverride = strings.TrimPrefix(arg, "--config=")
			if configOverride == "" {
				return "", nil, fmt.Errorf("缺少 --config 参数值")
			}
		default:
			forwarded = append(forwarded, arg)
		}
	}

	return configOverride, forwarded, nil
}
