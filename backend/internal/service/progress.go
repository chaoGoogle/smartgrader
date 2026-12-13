package service

import (
	"sync"
	"time"
)

// GradeProgress 描述某次批量初评/复测的实时进度，供前端进度条轮询。
type GradeProgress struct {
	AssignmentID    int64     `json:"assignment_id"`
	Running         bool      `json:"running"`
	Total           int       `json:"total"`
	Processed       int       `json:"processed"`
	Succeeded       int       `json:"succeeded"`
	Failed          int       `json:"failed"`
	CurrentStudent  string    `json:"current_student"`
	CurrentQuestion string    `json:"current_question"`
	LastError       string    `json:"last_error,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

var gradeProgressStore = struct {
	sync.Mutex
	items                map[int64]*GradeProgress
	activeSingleRegrades map[int64]int
	activeSubmissions    map[int64]bool
	activeMutations      map[int64]int
}{
	items:                make(map[int64]*GradeProgress),
	activeSingleRegrades: make(map[int64]int),
	activeSubmissions:    make(map[int64]bool),
	activeMutations:      make(map[int64]int),
}

// StartGradeProgress 标记某任务开始批量初评。
func StartGradeProgress(assignmentID int64, total int) {
	now := time.Now()
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	gradeProgressStore.items[assignmentID] = &GradeProgress{
		AssignmentID: assignmentID,
		Running:      true,
		Total:        total,
		StartedAt:    now,
		UpdatedAt:    now,
	}
}

// TryStartGradeProgress 在单次持锁内原子检查并占位批量批改/复测锁，消除 TOCTOU 竞态。
// 若该任务已在批改中返回 false；否则置 running=true 并返回 true。
func TryStartGradeProgress(assignmentID int64, total int) bool {
	now := time.Now()
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if cur, ok := gradeProgressStore.items[assignmentID]; ok && cur.Running {
		return false
	}
	if gradeProgressStore.activeSingleRegrades[assignmentID] > 0 || gradeProgressStore.activeMutations[assignmentID] > 0 {
		return false
	}
	gradeProgressStore.items[assignmentID] = &GradeProgress{
		AssignmentID: assignmentID,
		Running:      true,
		Total:        total,
		StartedAt:    now,
		UpdatedAt:    now,
	}
	return true
}

// SetGradeTotal 更新当前运行中任务的总份数（用于异步启动时先占位再加载提交列表）。
func SetGradeTotal(assignmentID int64, total int) {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if p, ok := gradeProgressStore.items[assignmentID]; ok {
		p.Total = total
		p.UpdatedAt = time.Now()
	}
}

// SetGradeCurrent 更新当前正在处理的学生/题目。
func SetGradeCurrent(assignmentID int64, student, question string) {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	p, ok := gradeProgressStore.items[assignmentID]
	if !ok {
		return
	}
	if student != "" {
		p.CurrentStudent = student
	}
	if question != "" {
		p.CurrentQuestion = question
	}
	p.UpdatedAt = time.Now()
}

// AdvanceGradeProgress 完成一份答卷后推进计数。
func AdvanceGradeProgress(assignmentID int64, failed bool) {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	p, ok := gradeProgressStore.items[assignmentID]
	if !ok {
		return
	}
	p.Processed++
	if failed {
		p.Failed++
	} else {
		p.Succeeded++
	}
	p.UpdatedAt = time.Now()
}

// SetGradeError 记录批量批改/复测过程中的错误信息，供前端轮询展示。
func SetGradeError(assignmentID int64, errMsg string) {
	if errMsg == "" {
		return
	}
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if p, ok := gradeProgressStore.items[assignmentID]; ok && p.LastError == "" {
		p.LastError = errMsg
		p.UpdatedAt = time.Now()
	}
}

// FinishGradeProgress 结束并保留最终结果（running=false）供前端读取最后一次状态。
// 当缓存条目超过 128 条时，清理超过 1 小时的非运行态历史记录，防止长期运行内存增长。
func FinishGradeProgress(assignmentID int64) {
	now := time.Now()
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if p, ok := gradeProgressStore.items[assignmentID]; ok {
		p.Running = false
		p.CurrentQuestion = ""
		p.UpdatedAt = now
	}
	if len(gradeProgressStore.items) > 128 {
		for id, p := range gradeProgressStore.items {
			if id != assignmentID && !p.Running && now.Sub(p.UpdatedAt) > time.Hour {
				delete(gradeProgressStore.items, id)
			}
		}
	}
}

// GetGradeProgress 读取进度；从未开始时返回 running=false 的空进度。
func GetGradeProgress(assignmentID int64) GradeProgress {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if p, ok := gradeProgressStore.items[assignmentID]; ok {
		return *p
	}
	return GradeProgress{AssignmentID: assignmentID, Running: false}
}

// TryStartSubmissionRegrade 原子占位单份答卷/逐题改判锁，防止与批量任务或同份答卷并发覆写。
func TryStartSubmissionRegrade(assignmentID, submissionID int64) bool {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if cur, ok := gradeProgressStore.items[assignmentID]; ok && cur.Running {
		return false
	}
	if gradeProgressStore.activeMutations[assignmentID] > 0 {
		return false
	}
	if gradeProgressStore.activeSubmissions[submissionID] {
		return false
	}
	gradeProgressStore.activeSubmissions[submissionID] = true
	gradeProgressStore.activeSingleRegrades[assignmentID]++
	return true
}

// FinishSubmissionRegrade 释放单份答卷/逐题改判锁。
func FinishSubmissionRegrade(assignmentID, submissionID int64) {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if !gradeProgressStore.activeSubmissions[submissionID] {
		return
	}
	delete(gradeProgressStore.activeSubmissions, submissionID)
	if gradeProgressStore.activeSingleRegrades[assignmentID] > 1 {
		gradeProgressStore.activeSingleRegrades[assignmentID]--
	} else {
		delete(gradeProgressStore.activeSingleRegrades, assignmentID)
	}
}

// TryStartAssignmentMutation 原子占位任务结构变更锁（增删改题、上传/删除答卷、删除任务），
// 防止与批量批改或单份改判产生 TOCTOU 并发冲突。
func TryStartAssignmentMutation(assignmentID int64) bool {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if cur, ok := gradeProgressStore.items[assignmentID]; ok && cur.Running {
		return false
	}
	if gradeProgressStore.activeSingleRegrades[assignmentID] > 0 {
		return false
	}
	gradeProgressStore.activeMutations[assignmentID]++
	return true
}

// FinishAssignmentMutation 释放任务结构变更锁。
func FinishAssignmentMutation(assignmentID int64) {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if gradeProgressStore.activeMutations[assignmentID] > 1 {
		gradeProgressStore.activeMutations[assignmentID]--
	} else {
		delete(gradeProgressStore.activeMutations, assignmentID)
	}
}

// IsGrading 判断某任务是否正在批量初评/复测或存在进行中的单份改判。
func IsGrading(assignmentID int64) bool {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	p, ok := gradeProgressStore.items[assignmentID]
	return (ok && p.Running) || gradeProgressStore.activeSingleRegrades[assignmentID] > 0
}
