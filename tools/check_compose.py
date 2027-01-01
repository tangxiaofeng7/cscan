"""Validate rendered Compose models without starting services."""

import argparse
import ipaddress
import json
import os
import re
import subprocess
import sys
from pathlib import Path


def check_development(config):
    # Compose omits host_ip when a short port mapping binds all interfaces.
    # Check every mapping, including extra services or a second IPv6 bind.
    expected = {"redis": 6379, "mongodb": 27017}
    for name, service in config["services"].items():
        if service.get("network_mode") == "host":
            raise ValueError(f"开发服务 {name} 不能使用主机网络")
        for port in service.get("ports", []):
            try:
                local = ipaddress.ip_address(port.get("host_ip")).is_loopback
            except ValueError:
                local = False
            if not local:
                raise ValueError(f"开发服务 {name} 的每个发布端口都必须绑定回环地址")
            if name in expected and port["target"] == expected[name] and port["protocol"] == "tcp":
                del expected[name]
    if expected:
        raise ValueError(f"开发环境缺少本地 TCP 端口 {sorted(expected)}")


def check_console(config):
    services = config["services"]
    networks = config["networks"]
    published = []
    for name, service in services.items():
        if service.get("network_mode"):
            raise ValueError(f"{name} 必须使用独立网络")
        for port in service.get("ports", []):
            published.append((name, port.get("host_ip"), port["target"], port["protocol"]))
    if published != [("edge", "127.0.0.1", 8080, "tcp")]:
        raise ValueError("只允许入口代理将 TCP 8080 发布到本机回环地址")
    for name in ("console", "db", "cache"):
        attached = services[name]["networks"]
        if not attached or not all(networks[n].get("internal") for n in attached):
            raise ValueError(f"{name} 只能接入内部网络")
    proxy = services["edge"]["networks"].keys()
    if not proxy & services["console"]["networks"].keys():
        raise ValueError("代理无法连接管理台")
    for name in ("db", "cache"):
        if proxy & services[name]["networks"].keys():
            raise ValueError(f"代理不能直连 {name}")


def check_redirect(config, root):
    ports = config["services"]["cscan-web"]["ports"]
    def published(target):
        matches = [str(p["published"]) for p in ports
                   if p["target"] == target and p["protocol"] == "tcp"]
        if len(matches) != 1 or not matches[0].isdigit():
            raise ValueError(f"Web TCP {target} 必须有唯一的对外端口")
        return matches[0]

    http, https = published(80), published(443)
    nginx = (root / "web/nginx.conf").read_text(encoding="utf-8")
    nginx = " ".join(re.sub(r"#.*", "", nginx).split())
    mapping = re.search(r"map \$http_host (\$\w+) \{([^}]*)\}", nginx)
    if (not mapping or f" ~:{http}$ :{https};" not in mapping[2]
            or f"return 301 https://$host{mapping[1]}$request_uri;" not in nginx):
        raise ValueError("HTTP 跳转与 Compose 发布的 HTTPS 端口不匹配")
    for name in ("README.md", "README_EN.md", "CLAUDE.md"):
        doc = (root / name).read_text(encoding="utf-8")
        if not re.search(rf"https://<[^>]+>:{https}\b", doc):
            raise ValueError(f"{name} 缺少默认 HTTPS 入口")


def check_rotation(config):
    if not config["services"]:
        raise ValueError("没有可检查的服务")
    for name, service in config["services"].items():
        if name == "cscan-worker":
            check_queue_storage(service, config.get("volumes", {}))
        log = service.get("logging", {})
        options = log.get("options", {})
        if log.get("driver") not in ("json-file", "local"):
            raise ValueError(f"{name} 未声明有界的本地日志策略")
        for key, pattern in (("max-size", r"[1-9][0-9]*[kmg]?"), ("max-file", r"[1-9][0-9]*")):
            if not re.fullmatch(pattern, str(options.get(key, "")), re.I):
                raise ValueError(f"{name} 需要有效的 {key} 日志轮转限制")


def check_queue_storage(service, volumes):
    """The queue and the log archive must survive container replacement."""
    if service.get("working_dir", "/app") != "/app":
        raise ValueError("Worker 工作目录必须与镜像的 /app 保持一致")
    protected = ("/app/log", "/app/log/result_queue")
    temporary = service.get("tmpfs", [])
    for target in [temporary] if isinstance(temporary, str) else temporary:
        if target.split(":", 1)[0].rstrip("/") in protected:
            raise ValueError("临时文件系统会遮盖 Worker 日志或本地队列")
    mounts = [v for v in service.get("volumes", []) if v.get("target", "").rstrip("/") in protected]
    if len(mounts) != 1 or mounts[0]["target"].rstrip("/") != "/app/log":
        raise ValueError("Worker 本地队列必须使用 /app/log 持久卷且不能被其他挂载遮盖")
    mount = mounts[0]
    if mount.get("read_only") or mount.get("type") != "volume" or mount.get("source") not in volumes:
        raise ValueError("Worker 日志与队列需要可写的具名卷")


def check_production(config):
    if "cscan-worker" not in config["services"]:
        raise ValueError("生产部署缺少待检查的 cscan-worker 服务")
    check_rotation(config)


def check_mongo(config, gib):
    db = config["services"]["mongodb"]
    memory = db["deploy"]["resources"]["limits"]["memory"]
    if int(memory) != gib * 1024**3:
        raise ValueError(f"MongoDB 渲染后的内存上限应为 {gib}G")
    files = db["ulimits"]["nofile"]
    soft, hard = (files["soft"], files["hard"]) if isinstance(files, dict) else (files, files)
    if not int(hard) >= int(soft) >= 64000:
        raise ValueError("MongoDB 文件描述符上限不足")


def check_worker_database(config):
    """The worker must not hold the database administrator credentials."""
    environment = config["services"]
    api_uri = environment["cscan-api"]["environment"]["CSCAN_MONGO_URI"]
    worker_env = environment["cscan-worker"]["environment"]
    worker_uri = worker_env.get("CSCAN_MONGO_URI", "")
    match = re.search(r"mongodb://([^:]+):([^@]*)@[^/]+/([^?]+)\?authSource=(\w+)", worker_uri)
    if not match or match.group(1) != "cscan-worker" or match.group(4) != "cscan":
        raise ValueError("Worker 必须使用最小权限账号 cscan-worker（authSource=cscan）连接 MongoDB")
    if match.group(2) == "" or match.group(3) != "cscan":
        raise ValueError("Worker Mongo URI 的密码或库名渲染不正确")
    root = re.search(r"mongodb://([^:]+):", api_uri)
    if not root or root.group(1) == "cscan-worker" or "authSource=admin" not in api_uri:
        raise ValueError("API 必须继续使用管理员账号（authSource=admin）")
    mounted = [v.get("source", "") for v in environment["mongodb"].get("volumes", [])]
    if not any(str(source).endswith("mongo-init-worker.js") for source in mounted):
        raise ValueError("MongoDB 必须挂载 docker/mongo-init-worker.js 以创建 Worker 最小权限账号")


def render_compose(root, file, *flags, source=None, **overrides):
    # Never load the operator's .env, print the rendered models or start
    # services. An inherited override must not hide a broken default.
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith(("CSCAN_", "COMPOSE_"))}
    for key in ("MONGO_ROOT_USERNAME", "MONGO_ROOT_PASSWORD", "MONGO_WORKER_PASSWORD",
                "REDIS_PASSWORD", "JWT_SECRET", "WORKER_KEY"):
        env["CSCAN_" + key] = "offline-test-value"

    command = ["docker", "compose", "--env-file", ".env.example", "-f", file,
               "config", "--no-env-resolution", "--format", "json", *flags]
    raw = subprocess.check_output(command, cwd=root, env=env | overrides, input=source,
                                  stderr=subprocess.PIPE, timeout=45)
    return json.loads(raw)


def check_deployments(root):
    development = render_compose(root, "docker-compose.dev.yaml")
    check_development(development)
    check_rotation(development)
    check_console(render_compose(root, "docker/console/compose.yaml"))
    check_production(render_compose(root, "docker-compose-worker.yaml", "--no-interpolate"))
    combined = render_compose(root, "docker-compose.yaml")
    check_production(combined)
    check_redirect(combined, root)
    check_mongo(combined, 2)
    check_worker_database(combined)
    check_mongo(render_compose(root, "docker-compose.yaml", CSCAN_MONGO_MEM_LIMIT="4G"), 4)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("policy", choices=["all", "console", "rotation", "redirect"])
    args = parser.parse_args()
    try:
        root = Path(__file__).resolve().parents[1]
        if args.policy == "all":
            check_deployments(root)
        elif args.policy == "redirect":
            check_redirect(json.load(sys.stdin), root)
        else:
            validate = check_console if args.policy == "console" else check_rotation
            validate(json.load(sys.stdin))
    except (KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as error:
        sys.exit(f"Compose 配置异常 {error}")
