package model

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// SubfinderProvider Subfinder数据源配置
// 安全说明:Keys 是敏感凭证,使用 json:"-" 永不序列化,调用方需显式脱敏
type SubfinderProvider struct {
	Id          primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Provider    string             `bson:"provider" json:"provider"`       // 数据源名称: binaryedge, censys, shodan, github等
	Keys        []string           `bson:"keys" json:"-"`                  // API密钥列表,永不序列化
	Status      string             `bson:"status" json:"status"`           // enable/disable
	Description string             `bson:"description" json:"description"` // 描述
	CreateTime  time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime  time.Time          `bson:"update_time" json:"updateTime"`

	// 轮换后仍需隐藏含旧凭据的备注，不能为脱敏而覆盖原文。
	DescriptionPrivate bool `bson:"description_private,omitempty" json:"-"`
}

func (doc *SubfinderProvider) ContainsKey(text string) bool {
	if doc == nil || text == "" {
		return false
	}
	for _, key := range doc.Keys {
		if key != "" && strings.Contains(text, key) {
			return true
		}
	}
	return false
}

// SubfinderProviderModel Subfinder数据源配置模型
type SubfinderProviderModel struct {
	coll *mongo.Collection
}

// NewSubfinderProviderModel 创建Subfinder数据源配置模型
func NewSubfinderProviderModel(db *mongo.Database) *SubfinderProviderModel {
	coll := db.Collection("subfinder_provider")

	// 创建索引
	ctx := context.Background()
	coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "provider", Value: 1}},
	})

	return &SubfinderProviderModel{coll: coll}
}

var ErrProviderConflict = errors.New("provider configuration changed")

// EditRevision 不向客户端暴露任何由密钥计算得到的值。
func (doc *SubfinderProvider) EditRevision() string {
	if doc == nil || doc.Id.IsZero() {
		return ""
	}
	return doc.Id.Hex() + "." + strconv.FormatInt(doc.UpdateTime.UnixMilli(), 10)
}

// 历史集合允许同名记录。遇到重复项时不能任选一条修改。
func (m *SubfinderProviderModel) FindByProvider(ctx context.Context, provider string) (*SubfinderProvider, error) {
	cursor, err := m.coll.Find(ctx, bson.M{"provider": provider}, options.Find().SetLimit(2))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var docs []SubfinderProvider
	if err := cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, nil
	}
	if len(docs) != 1 || docs[0].Id.IsZero() || docs[0].Provider != provider {
		return nil, ErrProviderConflict
	}
	return &docs[0], nil
}

// FindAll 查找所有配置
func (m *SubfinderProviderModel) FindAll(ctx context.Context) ([]SubfinderProvider, error) {
	cursor, err := m.coll.Find(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []SubfinderProvider
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// FindEnabled 查找所有启用的配置
func (m *SubfinderProviderModel) FindEnabled(ctx context.Context) ([]SubfinderProvider, error) {
	cursor, err := m.coll.Find(ctx, bson.M{"status": "enable"})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []SubfinderProvider
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

func (m *SubfinderProviderModel) ensureUniqueProvider(ctx context.Context) error {
	indexes := m.coll.Indexes()
	idx := mongo.IndexModel{
		Keys:    bson.D{{Key: "provider", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("unique_provider"),
	}
	_, err := indexes.CreateOne(ctx, idx)
	if !isIndexConflictError(err) {
		return err
	}
	// Docker 和旧部署可能已使用其他名称。让 MongoDB 按原名核验完整定义，
	// 不能仅凭键名就接受非唯一索引或部分索引。
	cursor, listErr := indexes.List(ctx)
	if listErr != nil {
		return listErr
	}
	var existing []struct {
		Name   string `bson:"name"`
		Keys   bson.D `bson:"key"`
		Unique bool   `bson:"unique"`
	}
	if listErr = cursor.All(ctx, &existing); listErr != nil {
		return listErr
	}
	for _, candidate := range existing {
		if !candidate.Unique || len(candidate.Keys) != 1 || candidate.Keys[0].Key != "provider" {
			continue
		}
		idx.Options.SetName(candidate.Name)
		if _, err = indexes.CreateOne(ctx, idx); !isIndexConflictError(err) {
			return err
		}
	}
	return err
}

// SaveIfCurrent 只在首次创建时建立唯一索引，不自动合并或删除历史重复项。
func (m *SubfinderProviderModel) SaveIfCurrent(ctx context.Context, current *SubfinderProvider, change SubfinderProvider, description *string) (*SubfinderProvider, error) {
	if change.Provider == "" || (change.Status != StatusEnable && change.Status != StatusDisable) {
		return nil, ErrProviderConflict
	}
	if current == nil {
		if len(change.Keys) == 0 {
			return nil, ErrProviderConflict
		}
		now := nextRecordTime(time.Time{})
		doc := SubfinderProvider{
			Id: primitive.NewObjectID(), Provider: change.Provider, Keys: change.Keys,
			Status: change.Status, CreateTime: now, UpdateTime: now,
		}
		if description != nil {
			doc.Description = *description
		}
		err := m.ensureUniqueProvider(ctx)
		if err == nil {
			_, err = m.coll.InsertOne(ctx, doc)
		}
		if mongo.IsDuplicateKeyError(err) {
			return nil, ErrProviderConflict
		}
		if err != nil {
			return nil, err
		}
		return &doc, nil
	}
	if current.Id.IsZero() || current.Provider != change.Provider {
		return nil, ErrProviderConflict
	}
	// 兼容旧文档的缺省字段。即使旧写入端未推进时间戳，也不能覆盖读取后的凭据变更。
	equal := func(field string, fallback, old any) bson.M {
		value := bson.M{"$ifNull": bson.A{"$" + field, fallback}}
		return bson.M{"$eq": bson.A{value, bson.M{"$literal": old}}}
	}
	filter := bson.M{"_id": current.Id, "$expr": bson.M{"$and": bson.A{
		equal("provider", "", current.Provider), equal("status", "", current.Status),
		equal("update_time", time.Time{}, current.UpdateTime), equal("keys", nil, current.Keys),
		equal("description", "", current.Description),
		equal("description_private", false, current.DescriptionPrivate),
	}}}
	next := *current
	next.Status, next.UpdateTime = change.Status, nextRecordTime(current.UpdateTime)
	set := bson.M{"status": next.Status, "update_time": next.UpdateTime}
	if len(change.Keys) > 0 {
		next.Keys = change.Keys
		set["keys"] = next.Keys
	}
	if description != nil {
		next.Description = *description
		set["description"] = next.Description
		next.DescriptionPrivate = false
	} else if current.ContainsKey(current.Description) {
		next.DescriptionPrivate = true
	}
	if next.DescriptionPrivate != current.DescriptionPrivate {
		set["description_private"] = next.DescriptionPrivate
	}
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": set}, options.Update().SetCollation(&options.Collation{Locale: "simple"}))
	if err != nil {
		return nil, err
	}
	if result.MatchedCount != 1 || result.ModifiedCount != 1 {
		return nil, ErrProviderConflict
	}
	return &next, nil
}

// Delete 删除配置
func (m *SubfinderProviderModel) Delete(ctx context.Context, id string) error {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return err
	}
	_, err = m.coll.DeleteOne(ctx, bson.M{"_id": oid})
	return err
}

// GetProviderConfig 获取所有启用的配置，返回map格式供Subfinder使用
func (m *SubfinderProviderModel) GetProviderConfig(ctx context.Context) (map[string][]string, error) {
	providers, err := m.FindEnabled(ctx)
	if err != nil {
		return nil, err
	}

	config := make(map[string][]string)
	for _, p := range providers {
		if len(p.Keys) > 0 {
			config[p.Provider] = p.Keys
		}
	}
	return config, nil
}

// SubfinderProviderInfo 数据源信息（用于前端展示）
var SubfinderProviderInfo = []struct {
	Provider    string `json:"provider"`
	Name        string `json:"name"`
	Description string `json:"description"`
	KeyFormat   string `json:"keyFormat"` // 密钥格式说明
	URL         string `json:"url"`       // 获取API密钥的URL
}{
	{"binaryedge", "BinaryEdge", "BinaryEdge网络安全数据平台", "API Key", "https://app.binaryedge.io/account/api"},
	{"bufferover", "BufferOver", "BufferOver DNS数据", "API Key", "https://tls.bufferover.run/"},
	{"c99", "C99", "C99子域名枚举", "API Key", "https://api.c99.nl/"},
	{"censys", "Censys", "Censys互联网搜索引擎", "API_ID:API_SECRET", "https://censys.io/account/api"},
	{"certspotter", "CertSpotter", "证书透明度日志监控", "API Key", "https://sslmate.com/account/api_credentials"},
	{"chaos", "Chaos", "ProjectDiscovery Chaos数据", "API Key", "https://chaos.projectdiscovery.io/"},
	{"chinaz", "Chinaz", "站长之家", "API Key", "https://www.chinaz.com/"},
	{"dnsdb", "DNSDB", "Farsight DNSDB", "API Key", "https://www.dnsdb.info/"},
	{"fofa", "FOFA", "FOFA网络空间搜索引擎", "email:key (例如: user@example.com:xxxxxxxx)", "https://fofa.info/userInfo"},
	{"fullhunt", "FullHunt", "FullHunt攻击面管理", "API Key", "https://fullhunt.io/"},
	{"github", "GitHub", "GitHub代码搜索", "Personal Access Token", "https://github.com/settings/tokens"},
	{"hunter", "Hunter", "鹰图平台", "API Key", "https://hunter.qianxin.com/home/myInfo"},
	{"intelx", "IntelX", "Intelligence X", "API Key", "https://intelx.io/account?tab=developer"},
	{"netlas", "Netlas", "Netlas网络资产搜索", "API Key", "https://netlas.io/"},
	{"passivetotal", "PassiveTotal", "RiskIQ PassiveTotal", "email:key", "https://community.riskiq.com/settings"},
	{"quake", "Quake", "360 Quake", "API Key", "https://quake.360.net/quake/#/personal?tab=message"},
	{"robtex", "Robtex", "Robtex DNS数据", "API Key", "https://www.robtex.com/dashboard/"},
	{"securitytrails", "SecurityTrails", "SecurityTrails DNS历史", "API Key", "https://securitytrails.com/app/account/credentials"},
	{"shodan", "Shodan", "Shodan搜索引擎", "API Key", "https://account.shodan.io/"},
	{"threatbook", "ThreatBook", "微步在线", "API Key", "https://x.threatbook.com/v5/myApi"},
	{"virustotal", "VirusTotal", "VirusTotal", "API Key", "https://www.virustotal.com/gui/my-apikey"},
	{"whoisxmlapi", "WhoisXML API", "WhoisXML API", "API Key", "https://whoisxmlapi.com/"},
	{"zoomeye", "ZoomEye", "ZoomEye网络空间搜索", "API Key", "https://www.zoomeye.org/profile"},
	{"zoomeyeapi", "ZoomEye API", "ZoomEye API (国际版)", "API Key", "https://www.zoomeye.org/profile"},
	{"bevigil", "BeVigil", "BeVigil移动应用安全", "API Key", "https://bevigil.com/"},
	{"builtwith", "BuiltWith", "BuiltWith技术分析", "API Key", "https://builtwith.com/"},
	{"dnsrepo", "DNSRepo", "DNSRepo DNS记录", "API Key", "https://dnsrepo.noc.org/"},
	{"facebook", "Facebook", "Facebook证书透明度", "App ID|App Secret", "https://developers.facebook.com/"},
	{"redhuntlabs", "RedHunt Labs", "RedHunt Labs攻击面侦察", "API Key", "https://devportal.redhuntlabs.com/"},
	{"hackertarget", "HackerTarget", "HackerTarget在线扫描(可选Key)", "API Key", "https://hackertarget.com/scan-membership/"},
	{"reconeer", "Reconeer", "Reconeer子域名侦察", "API Key", "https://www.reconeer.com/"},
	{"urlscan", "URLScan", "URLScan.io网页扫描", "API Key", "https://urlscan.io/user/profile/"},
}
