package main

import (
	"errors"
	"os"
	"strings"
)

type AppTemplate struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Image         string `json:"image"`
	CPUMillicores int64  `json:"cpu_millicores"`
	MemoryMB      int64  `json:"memory_mb"`
	InternalPort  int    `json:"internal_port"`
}

func getTemplate(id string) (AppTemplate, error) {
	switch id {
	case "nginx":
		image := os.Getenv("MINIPOD_NGINX_IMAGE")

		if !strings.Contains(image, "@sha256:") {
			return AppTemplate{},
				errors.New("pinned image required")
		}

		return AppTemplate{
			ID:            "nginx",
			Name:          "Nginx",
			Description:   "Lightweight web server",
			Image:         image,
			CPUMillicores: 250,
			MemoryMB:      128,
			InternalPort:  80,
		}, nil

	default:
		return AppTemplate{},
			errors.New("template not found")
	}
}
