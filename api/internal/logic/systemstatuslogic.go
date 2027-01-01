package logic

import (
	"context"
	"errors"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"
)

const firstDeployCompletedKey = "first_deploy_completed"

// SystemStatusResp 系统状态响应
type SystemStatusResp struct {
	Code            int    `json:"code"`
	Msg             string `json:"msg"`
	HasUsers        bool   `json:"hasUsers"`        // 是否已有用户（false=首次部署）
	IsFirstDeploy   bool   `json:"isFirstDeploy"`   // 是否为首次部署
	RegisterEnabled bool   `json:"registerEnabled"` // 注册功能是否开放
}

// SystemStatusLogic 系统状态检测逻辑
type SystemStatusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSystemStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SystemStatusLogic {
	return &SystemStatusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Read the marker and the user count on the primary. An empty user collection
// cannot override a completed deployment, even after accounts are removed.
func primaryDatabase(s *svc.ServiceContext) *mongo.Database {
	return s.MongoClient.Database(s.Config.Mongo.DbName, options.Database().SetReadPreference(readpref.Primary()))
}

type registrationDecision struct {
	types.RegistrationConfig
	first    bool
	markerID bson.RawValue
}

func (policy *registrationDecision) deploymentCompleted(ctx context.Context, db *mongo.Database) (bool, error) {
	c, err := db.Collection("system_config").Find(ctx, settingIdentity(firstDeployCompletedKey), options.Find().SetLimit(2))
	if err != nil {
		return false, err
	}
	var rows []bson.Raw
	if err := c.All(ctx, &rows); err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	if len(rows) != 1 {
		return false, errors.New("ambiguous setup state")
	}

	// BSON decoding into a bool may coerce a number or silently accept null.
	// Reject duplicate fields and array-valued keys matched by MongoDB equality.
	fields, err := rows[0].Elements()
	if err != nil {
		return false, err
	}
	values := make(map[string]bson.RawValue, 3)
	for _, field := range fields {
		name := strings.ToLower(field.Key())
		switch name {
		case "_id", "key", "value":
			if name != field.Key() || values[name].Type != 0 {
				return false, errors.New("ambiguous setup field")
			}
			values[name] = field.Value()
		}
	}
	stored, keyOK := values["key"].StringValueOK()
	done, flagOK := values["value"].BooleanOK()
	if !keyOK || stored != firstDeployCompletedKey || !flagOK || !validSettingID(values["_id"], firstDeployCompletedKey) {
		return false, errors.New("invalid setup state")
	}
	policy.markerID = values["_id"]
	return done, nil
}

func (policy registrationDecision) markDeploymentCompleted(ctx context.Context, db *mongo.Database) {
	// Create only the reserved marker. A pre-existing marker can be sealed
	// only if the same record still has the exact scalar key and false flag.
	create := policy.markerID.Type == 0
	filter := bson.M{"key": firstDeployCompletedKey, "_id": "system_config:" + firstDeployCompletedKey}
	update := bson.M{"$setOnInsert": bson.M{"value": true}}
	if !create {
		filter["_id"] = policy.markerID
		filter["$expr"] = bson.M{"$eq": bson.A{bson.A{"$key", "$value"}, bson.A{firstDeployCompletedKey, false}}}
		update = bson.M{"$set": bson.M{"value": true}}
	}
	_, err := db.Collection("system_config").UpdateOne(ctx, filter, update, options.Update().SetUpsert(create))
	if err != nil {
		// The user already exists. Do not report an unsuccessful registration
		// or invite another insert. A subsequent status check retries the write.
		logx.Errorf("[SystemStatus] mark first deploy completed failed: %T", err)
	}
}

func registrationPolicy(ctx context.Context, s *svc.ServiceContext) (registrationDecision, error) {
	cfg, _, err := loadRegistrationConfig(ctx, s)
	policy := registrationDecision{RegistrationConfig: cfg}
	if err != nil {
		return policy, err
	}
	db := primaryDatabase(s)
	done, err := policy.deploymentCompleted(ctx, db)
	if err != nil || done {
		return policy, err
	}
	count, err := model.NewUserModel(db).Count(ctx, bson.M{})
	if err != nil {
		return policy, err
	}
	policy.first = count == 0
	if !policy.first {
		policy.markDeploymentCompleted(ctx, db)
	}
	return policy, nil
}

// Check 检查系统是否已有用户（公开接口，无需认证）
func (l *SystemStatusLogic) Check() (*SystemStatusResp, error) {
	policy, err := registrationPolicy(l.ctx, l.svcCtx)
	if err != nil {
		return &SystemStatusResp{Code: 500, Msg: "系统状态读取失败"}, nil
	}
	return &SystemStatusResp{
		Code:            0,
		Msg:             "success",
		HasUsers:        !policy.first,
		IsFirstDeploy:   policy.first,
		RegisterEnabled: policy.first || policy.Enabled,
	}, nil
}
