package worker

import (
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/mongo"
)

// InitMongoLogger 初始化 MongoDB 直写日志器。日志先落本地分段再批量上传 worker_log 集合，
// 数据库变慢/中断时留在本地续传，进程异常退出时由下一个进程续传。run 为 nil 时只输出控制台。
func InitMongoLogger(db *mongo.Database, workerName string, run *RunDir) error {
	if run == nil {
		logx.Info("[MongoLogger] run dir unavailable, worker logs stay on console only")
		return nil
	}
	if err := InitGlobalMongoLogger(db, workerName, run); err != nil {
		return err
	}
	logx.Infof("[MongoLogger] Initialized: worker=%s, collection=worker_log", workerName)
	return nil
}
