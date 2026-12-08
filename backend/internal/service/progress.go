package service

import (
	"sync"
	"time"
)

// GradeProgress 描述某次批量初评的实时进度，供前端进度条轮询。
type GradeProgress struct {
	AssignmentID    int64     `json:"assignment_id"`
	Running         bool      `json:"running"`
	Total           int       `json:"total"`
	Processed       int       `json:"processed"`
	Failed          int       `json:"failed"`
	CurrentStudent  string    `json:"current_student"`
	CurrentQuestion string    `json:"current_question"`
	StartedAt       time.Time `json:"started_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

var gradeProgressStore = struct {
	sync.Mutex
	items map[int64]*GradeProgress
}{items: make(map[int64]*GradeProgress)}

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
	}
	p.UpdatedAt = time.Now()
}

// FinishGradeProgress 结束并保留最终结果（running=false）供前端读取最后一次状态。
func FinishGradeProgress(assignmentID int64) {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	if p, ok := gradeProgressStore.items[assignmentID]; ok {
		p.Running = false
		p.CurrentQuestion = ""
		p.UpdatedAt = time.Now()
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

// IsGrading 判断某任务是否正在批量初评。
func IsGrading(assignmentID int64) bool {
	gradeProgressStore.Lock()
	defer gradeProgressStore.Unlock()
	p, ok := gradeProgressStore.items[assignmentID]
	return ok && p.Running
}
