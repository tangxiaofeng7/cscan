package model

import (
	"context"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
)

func assessedPhase(p TaskPhaseSummary) bool {
	return (p.Phase == "poc" || p.Phase == "pocscan") &&
		(p.Status == TaskPhaseComplete || p.Status == TaskPhasePartial) &&
		p.VulnerabilityConclusion != VulnerabilityConclusionNotEvaluated &&
		(p.Coverage.Succeeded > 0 || p.Vulnerabilities > 0)
}

// Task completion alone says nothing about risk assessment. In particular,
// older summaries can say NO_FINDINGS even if every check was inapplicable.
func HasRiskAssessmentEvidence(summary *TaskScanSummary) bool {
	if summary == nil {
		return false
	}
	if summary.VulnerabilityConclusion == VulnerabilityConclusionFindings && summary.Vulnerabilities > 0 {
		return true
	}
	for _, phase := range summary.Phases {
		if assessedPhase(phase) {
			return true
		}
	}
	return false
}

func summaryCountIssue(s *TaskScanSummary) string {
	if s.Vulnerabilities < 0 ||
		(s.VulnerabilityConclusion == VulnerabilityConclusionFindings && s.Vulnerabilities == 0) ||
		(s.VulnerabilityConclusion == VulnerabilityConclusionNoFindings && s.Vulnerabilities > 0) {
		return "finding_count_mismatch"
	}
	if s.Assets < 0 {
		return "coverage_incomplete"
	}
	return ""
}

// 老摘要的成功标记可能和阶段回执不符。仍允许全部不适用的任务结束，但不能据此评分。
func consistentSuccess(summary *TaskScanSummary) bool {
	if summary == nil || !summary.Complete || summary.Outcome != TaskStatusSuccess ||
		blockingWarning(summary.WarningCodes) != "" || summaryCountIssue(summary) != "" {
		return false
	}
	for _, p := range summary.Phases {
		if phaseIssue(p) != "" || p.Vulnerabilities > summary.Vulnerabilities {
			return false
		}
	}
	return true
}

// ConfirmedOutcome 在发出终态回执前核对保存结果。旧摘要可能只在阶段记录中保留错误。
func (task *MainTask) ConfirmedOutcome(reported string) (string, []string) {
	s := task.ScanSummary
	if reported == TaskStatusSuccess && task.Status == TaskStatusSuccess && consistentSuccess(s) {
		return reported, nil
	}
	if task.Status == TaskStatusFailure || (s != nil && s.Outcome == TaskStatusFailure) {
		reported = TaskStatusFailure
	} else if reported == TaskStatusSuccess {
		reported = TaskStatusPartial
	}
	if s == nil {
		return reported, []string{"summary_missing"}
	}
	codes := append([]string(nil), s.WarningCodes...)
	if issue := summaryCountIssue(s); issue != "" {
		codes = append(codes, issue)
	}
	for _, p := range s.Phases {
		if issue := phaseIssue(p); issue != "" {
			codes = append(codes, issue)
			codes = append(codes, p.ReasonCodes...)
		}
	}
	return reported, uniqueSortedStrings(codes)
}

// CompleteRiskAssessmentExpr applies the same consistency checks to persisted
// summaries before counting either evaluated tasks or their linked assets.
func CompleteRiskAssessmentExpr(summary string) bson.M {
	phases := bson.M{"$objectToArray": bson.M{"$ifNull": bson.A{summary + ".phases", bson.M{}}}}
	number := func(path string) bson.M { return bson.M{"$ifNull": bson.A{path, 0}} }
	quiet := func(path string) bson.M {
		return bson.M{"$setIsSubset": bson.A{bson.M{"$ifNull": bson.A{path, bson.A{}}}, informationalCodes}}
	}
	const p = "$$item.v."
	const c = p + "coverage."
	total, found, succeeded := number(summary+".vulnerabilities"), number(p+"vulnerabilities"), number(c+"succeeded")
	risk := bson.M{"$in": bson.A{p + "phase", bson.A{"poc", "pocscan"}}}
	complete := bson.M{"$eq": bson.A{p + "status", TaskPhaseComplete}}
	// BSON 的类型排序可能让字符串也满足 $gt: 0。计数须为非负整数。
	count := func(value bson.M) bson.M {
		return bson.M{"$and": bson.A{
			bson.M{"$in": bson.A{bson.M{"$type": value}, bson.A{"int", "long"}}},
			bson.M{"$gte": bson.A{value, 0}},
		}}
	}
	unless := func(conclusion string, condition bson.M) bson.M {
		return bson.M{"$or": bson.A{
			bson.M{"$ne": bson.A{p + "vulnerability_conclusion", conclusion}}, condition,
		}}
	}
	consistent := bson.A{
		quiet(p + "reason_codes"),
		count(found), count(succeeded), count(number(p + "assets")), count(number(c + "skipped")),
		bson.M{"$lte": bson.A{found, total}},
		bson.M{"$ne": bson.A{p + "vulnerability_conclusion", VulnerabilityConclusionPartiallyEvaluated}},
		bson.M{"$or": bson.A{
			bson.M{"$eq": bson.A{p + "status", TaskPhaseSkippedNotApplicable}},
			bson.M{"$and": bson.A{
				complete,
				bson.M{"$eq": bson.A{number(c + "skipped"), 0}},
				bson.M{"$in": bson.A{number(c + "input"), bson.A{0, succeeded}}},
				bson.M{"$in": bson.A{number(c + "attempted"), bson.A{0, succeeded}}},
				unless(VulnerabilityConclusionNotEvaluated, bson.M{"$not": bson.A{risk}}),
				unless(VulnerabilityConclusionFindings, bson.M{"$gt": bson.A{found, 0}}),
				unless(VulnerabilityConclusionNoFindings, bson.M{"$eq": bson.A{found, 0}}),
			}},
		}},
	}
	for _, field := range []string{"timed_out", "failed", "unconfirmed", "uncovered"} {
		consistent = append(consistent, bson.M{"$eq": bson.A{number(c + field), 0}})
	}
	across := func(op string, conditions bson.A) bson.M {
		return bson.M{op: bson.A{bson.M{"$map": bson.M{"input": phases, "as": "item", "in": bson.M{"$and": conditions}}}}}
	}
	return bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{summary + ".outcome", TaskStatusSuccess}},
		bson.M{"$eq": bson.A{summary + ".complete", true}},
		count(total), count(number(summary + ".assets")),
		quiet(summary + ".warning_codes"),
		across("$allElementsTrue", consistent),
		bson.M{"$or": bson.A{
			bson.M{"$and": bson.A{
				bson.M{"$eq": bson.A{summary + ".vulnerability_conclusion", VulnerabilityConclusionFindings}},
				bson.M{"$gt": bson.A{total, 0}},
			}},
			bson.M{"$and": bson.A{
				bson.M{"$eq": bson.A{summary + ".vulnerability_conclusion", VulnerabilityConclusionNoFindings}},
				bson.M{"$eq": bson.A{total, 0}},
				across("$anyElementTrue", bson.A{risk, complete, bson.M{"$gt": bson.A{succeeded, 0}}}),
			}},
		}},
	}}
}

// Manual attribution is separate from an observed taskId. Legacy imports
// with only the former overloaded ID are deliberately treated as unverified.
func AssetAssessmentEvidenceFilter() bson.M {
	return bson.M{
		"taskId": bson.M{"$type": "string", "$ne": ""},
		"$or": bson.A{
			bson.M{"source": bson.M{"$ne": "import"}},
			bson.M{"business_task_id": bson.M{"$exists": true}},
			bson.M{"update": true, "last_task_id": bson.M{"$exists": true}, "$expr": bson.M{"$ne": bson.A{"$taskId", "$last_task_id"}}},
		},
	}
}

// The task is already terminal. A report storage failure must never alter its
// outcome or trigger a retry. Report readers flag missing evidence separately.
func (m *MainTaskModel) recordCompletedReport(ctx context.Context, id, generation, status string) {
	if status != TaskStatusSuccess && status != TaskStatusPartial {
		return
	}
	captureCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := CaptureTaskReportEvidence(captureCtx, m.coll.Database(), id, generation); err != nil {
		logx.Errorf("report evidence unavailable for completed task %s: %v", id, err)
	}
}
