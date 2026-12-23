# hyperproxy

build (requires libvips-dev; ffmpeg is needed at runtime for APNG):
```sh
go build
```

## config

YAML, read from `HYPERPROXY_CONFIG` (default: `/etc/hyperproxy/config`). The path is a file, or a directory whose files are merged. Nothing at the default path means an empty config.

```yaml
server:
  port: "8080"
backends:
  memcachedAddr: "memcached:11211"
observability:
  traceEndpoint: "" # OTLP/HTTP endpoint; empty disables tracing
image:
  resizeConcurrency: 0 # number of images resized at the same time (0: GOMAXPROCS)
userAgents: # User-Agent sent to a host by /summary and /image (default: "hyperproxy bot")
  example.com: "examplebot/1.0"
```

env (deprecated, overrides the config when set):
- `PORT`: `server.port`
- `MEMCACHED_HOST`: `backends.memcachedAddr`
- `HYPERPROXY_TRACE_ENDPOINT`: `observability.traceEndpoint`
- `HYPERPROXY_RESIZE_CONCURRENCY`: `image.resizeConcurrency`
