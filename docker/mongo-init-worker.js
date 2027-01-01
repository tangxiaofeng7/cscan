// Worker 节点专用 MongoDB 账号（最小权限）。
// Worker 只写扫描结果与任务状态、只读配置：不能改用户、组织、配置，也不能删除数据。
// 由 mongo-init.js 在初始化数据卷时自动执行；升级已有数据卷时按 README 手动执行一次即可（可重复执行，用于轮换密码）。

var workerPassword = process.env.CSCAN_MONGO_WORKER_PASSWORD || "";
if (!workerPassword) {
    print("CSCAN 未设置 CSCAN_MONGO_WORKER_PASSWORD，未创建 Worker 专用账号（见 README「Worker 数据库最小权限」）");
} else {
    // 结果与任务状态：查询、写入（含 upsert 与建索引），不含删除
    var writeCollections = [
        "maintask", "executor_task", "asset", "asset_history", "asset_target_meta", "scan_diff",
        "vul", "jsfinder", "dirscan_result", "cert", "worker_log", "proxy_request_log",
        // 任务收尾：变化基线与报告证据（GridFS）
        "workspace_baseline", "task_report_evidence.files", "task_report_evidence.chunks"
    ];
    // 配置：只读。任务完成通知由 Worker 发送，需要读取通知渠道与全局高危过滤
    var readCollections = [
        "blacklist_config", "builtin_seed_history", "fingerprint", "active_fingerprint",
        "http_service_mapping", "http_service_config", "custom_poc", "nuclei_template",
        "tag_mapping", "weakpass_dict", "subfinder_provider", "subdomain_dict",
        "jsfinder_config", "dirscan_dict", "task_profile", "proxy_config", "schema_migrations",
        "notify_config", "system_config"
    ];

    var privileges = [];
    writeCollections.forEach(function (name) {
        privileges.push({
            resource: { db: "cscan", collection: name },
            actions: ["find", "insert", "update", "createIndex", "listIndexes", "createCollection"]
        });
    });
    readCollections.forEach(function (name) {
        privileges.push({ resource: { db: "cscan", collection: name }, actions: ["find"] });
    });
    // Worker 启动时校验 executor_task 的唯一索引（迁移本身由 API 完成）：
    // 校验先确认集合存在，需要库级的 listCollections（只暴露集合名）
    privileges.push({ resource: { db: "cscan", collection: "" }, actions: ["listCollections"] });

    if (db.getRole("cscanWorkerRole")) {
        // 直接发 updateRole 命令：mongosh 的 db.updateRole 参数顺序与旧版 mongo shell 不同
        db.runCommand({ updateRole: "cscanWorkerRole", privileges: privileges, roles: [] });
    } else {
        db.createRole({ role: "cscanWorkerRole", privileges: privileges, roles: [] });
    }

    var workerRoles = [{ role: "cscanWorkerRole", db: "cscan" }];
    if (db.getUser("cscan-worker")) {
        db.updateUser("cscan-worker", { pwd: workerPassword, roles: workerRoles });
    } else {
        db.createUser({ user: "cscan-worker", pwd: workerPassword, roles: workerRoles });
    }
    print("CSCAN 已创建 Worker 专用账号 cscan-worker（角色 cscanWorkerRole，仅结果写入与配置读取）");
}
