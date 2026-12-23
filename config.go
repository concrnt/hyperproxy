package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"go.yaml.in/yaml/v4"
)

type Config struct {
	Server struct {
		Port string `yaml:"port"`
	} `yaml:"server"`
	Backends struct {
		MemcachedAddr string `yaml:"memcachedAddr"`
	} `yaml:"backends"`
	Observability struct {
		TraceEndpoint string `yaml:"traceEndpoint"`
	} `yaml:"observability"`
	Image struct {
		ResizeConcurrency int `yaml:"resizeConcurrency"`
	} `yaml:"image"`
	UserAgents map[string]string `yaml:"userAgents"`
}

func loadConfig() (Config, error) {
	var config Config
	config.Server.Port = "8080"

	path := os.Getenv("HYPERPROXY_CONFIG")
	explicit := path != ""
	if !explicit {
		path = "/etc/hyperproxy/config"
	}

	info, err := os.Stat(path)
	if err == nil {
		files := []string{path}
		if info.IsDir() {
			files, _ = filepath.Glob(filepath.Join(path, "*"))
		}
		for _, file := range files {
			data, err := os.ReadFile(file)
			// ConfigMap のマウントは ..data などのディレクトリを同じ階層に置く
			if errors.Is(err, syscall.EISDIR) {
				continue
			}
			if err != nil {
				return config, err
			}
			err = yaml.Load(data, &config)
			if err != nil {
				return config, err
			}
		}
	} else if explicit || !os.IsNotExist(err) {
		return config, err
	}

	if v := os.Getenv("PORT"); v != "" {
		config.Server.Port = v
	}
	if v := os.Getenv("MEMCACHED_HOST"); v != "" {
		config.Backends.MemcachedAddr = v
	}
	if v := os.Getenv("HYPERPROXY_TRACE_ENDPOINT"); v != "" {
		config.Observability.TraceEndpoint = v
	}
	if v, err := strconv.Atoi(os.Getenv("HYPERPROXY_RESIZE_CONCURRENCY")); err == nil && v > 0 {
		config.Image.ResizeConcurrency = v
	}

	return config, nil
}
