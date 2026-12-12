package service

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/security"
)

// ErrReviewGateLocked is returned when an official export is attempted while any submission is not teacher_confirmed.
var ErrReviewGateLocked = errors.New("存在未完成人工终审确认的答卷，禁止导出正式成绩单")

// ExportAssignmentExcel builds a 2-sheet XLSX gradebook ("成绩总表" + "分题明细") for assignmentID.
// When official is true, every submission must be in status teacher_confirmed (and at least 1 submission must exist),
// otherwise ErrReviewGateLocked is returned.
func ExportAssignmentExcel(conn *sql.DB, assignmentID int64, official bool) ([]byte, string, error) {
	var title, courseName, rosterRaw string
	var totalScore float64
	err := conn.QueryRow(
		`SELECT title, course_name, total_score, roster_json FROM assignments WHERE id = ?`,
		assignmentID,
	).Scan(&title, &courseName, &totalScore, &rosterRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", fmt.Errorf("作业任务 %d 不存在", assignmentID)
	}
	if err != nil {
		return nil, "", fmt.Errorf("查询作业任务失败：%w", err)
	}

	questions, err := loadAssignmentQuestions(conn, assignmentID)
	if err != nil {
		return nil, "", err
	}

	subs, err := loadAllSubmissions(conn, assignmentID)
	if err != nil {
		return nil, "", err
	}

	var rawRoster []model.RosterEntry
	_ = json.Unmarshal([]byte(rosterRaw), &rawRoster)
	roster := make([]model.RosterEntry, 0, len(rawRoster))
	rosterByNo := make(map[string]model.RosterEntry, len(rawRoster))
	hasGradeOrClass := false
	for _, r := range rawRoster {
		key := strings.ToLower(strings.TrimSpace(r.StudentNo))
		if key == "" {
			continue
		}
		if _, dup := rosterByNo[key]; dup {
			continue
		}
		rosterByNo[key] = r
		roster = append(roster, r)
		if strings.TrimSpace(r.Grade) != "" || strings.TrimSpace(r.ClassName) != "" {
			hasGradeOrClass = true
		}
	}
	submittedNo := make(map[string]bool, len(subs))
	for _, s := range subs {
		submittedNo[strings.ToLower(strings.TrimSpace(s.StudentNo))] = true
	}
	missingRoster := make([]model.RosterEntry, 0)
	for _, r := range roster {
		sno := strings.ToLower(strings.TrimSpace(r.StudentNo))
		if sno != "" && !submittedNo[sno] {
			missingRoster = append(missingRoster, r)
		}
	}

	unconfirmed := 0
	for _, s := range subs {
		if s.ReviewStatus != model.StatusTeacherConfirmed {
			unconfirmed++
		}
	}
	if official && (len(subs) == 0 || unconfirmed > 0) {
		return nil, "", ErrReviewGateLocked
	}

	gradeMapBySub, err := loadGradesByAssignment(conn, assignmentID)
	if err != nil {
		return nil, "", err
	}
	if official && len(questions) > 0 {
		for _, s := range subs {
			gmap := gradeMapBySub[s.ID]
			for _, q := range questions {
				if _, ok := gmap[q.ID]; !ok {
					return nil, "", ErrReviewGateLocked
				}
			}
		}
	}

	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	const summarySheet = "成绩总表"
	const detailSheet = "分题明细"

	defaultSheet := f.GetSheetName(0)
	if err := f.SetSheetName(defaultSheet, summarySheet); err != nil {
		return nil, "", fmt.Errorf("rename summary sheet: %w", err)
	}
	if _, err := f.NewSheet(detailSheet); err != nil {
		return nil, "", fmt.Errorf("create detail sheet: %w", err)
	}

	headerStyle, _ := f.NewStyle(&excelize.Style{
		Fill: excelize.Fill{
			Type:    "pattern",
			Color:   []string{"#1D4ED8"},
			Pattern: 1,
		},
		Font: &excelize.Font{
			Bold:  true,
			Color: "#FFFFFF",
		},
		Alignment: &excelize.Alignment{
			Horizontal: "center",
			Vertical:   "center",
		},
	})

	// Sheet 1: 成绩总表
	titlePrefix := "【正式签发成绩单】"
	if !official {
		titlePrefix = "【草案预览 - 尚未完成全量人工终审】"
	}
	missingNote := ""
	if len(missingRoster) > 0 {
		missingNote = fmt.Sprintf("（实交 %d / 应交 %d，缺交 %d 人）", len(subs), len(subs)+len(missingRoster), len(missingRoster))
	}
	banner := security.SanitizeExcelCell(fmt.Sprintf("%s %s（%s）%s", titlePrefix, title, courseName, missingNote))
	_ = f.SetCellValue(summarySheet, "A1", banner)

	headers := make([]string, 0, len(questions)+8)
	headers = append(headers, "学号", "姓名")
	if hasGradeOrClass {
		headers = append(headers, "年级", "班级")
	}
	for _, q := range questions {
		headers = append(headers, fmt.Sprintf("%s (%g分)", q.QuestionNo, q.MaxScore))
	}
	headers = append(headers, "AI初评草案", "教师终审总分", "复核状态", "教师评语")

	for colIdx, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(colIdx+1, 3)
		_ = f.SetCellValue(summarySheet, cell, security.SanitizeExcelCell(h))
		_ = f.SetCellStyle(summarySheet, cell, cell, headerStyle)
	}

	qSum := make(map[int64]float64, len(questions))
	qCnt := make(map[int64]int, len(questions))

	for rowOffset, sub := range subs {
		rowNum := 4 + rowOffset
		subGrades := gradeMapBySub[sub.ID]

		col := 1
		setSummaryCell := func(val any) {
			cell, _ := excelize.CoordinatesToCellName(col, rowNum)
			_ = f.SetCellValue(summarySheet, cell, val)
			col++
		}

		setSummaryCell(security.SanitizeExcelCell(sub.StudentNo))
		setSummaryCell(security.SanitizeExcelCell(sub.StudentName))
		if hasGradeOrClass {
			entry := rosterByNo[strings.ToLower(strings.TrimSpace(sub.StudentNo))]
			setSummaryCell(security.SanitizeExcelCell(entry.Grade))
			setSummaryCell(security.SanitizeExcelCell(entry.ClassName))
		}

		isUngraded := sub.ReviewStatus == model.StatusPendingOCR || sub.ReviewStatus == model.StatusOCRFailed
		ungradedLabel := "待批改"
		if sub.ReviewStatus == model.StatusOCRFailed {
			ungradedLabel = "OCR失败"
		}
		for _, q := range questions {
			if isUngraded {
				setSummaryCell(ungradedLabel)
				continue
			}
			g, ok := subGrades[q.ID]
			if !ok {
				setSummaryCell("未评")
				continue
			}
			val := g.AIDraftScore
			if g.FinalScore != nil {
				val = *g.FinalScore
			}
			setSummaryCell(math.Round(val*10) / 10)
			qSum[q.ID] += val
			qCnt[q.ID]++
		}

		if isUngraded {
			setSummaryCell(ungradedLabel)
		} else {
			setSummaryCell(math.Round(sub.AIDraftTotal*10) / 10)
		}
		if sub.FinalTotal != nil {
			setSummaryCell(math.Round(*sub.FinalTotal*10) / 10)
		} else {
			setSummaryCell("待终审")
		}
		statusLabel := "待人工复核(草案)"
		switch sub.ReviewStatus {
		case model.StatusTeacherConfirmed:
			statusLabel = "已人工终审"
		case model.StatusPendingOCR:
			statusLabel = "待批改(未OCR)"
		case model.StatusOCRFailed:
			statusLabel = "OCR识别失败"
		}
		setSummaryCell(statusLabel)
		setSummaryCell(security.SanitizeExcelCell(sub.TeacherComment))
	}

	// 追加缺交学生行，避免大班漏交在成绩总表中隐形
	for mIdx, mr := range missingRoster {
		rowNum := 4 + len(subs) + mIdx
		col := 1
		setMissingCell := func(val any) {
			cell, _ := excelize.CoordinatesToCellName(col, rowNum)
			_ = f.SetCellValue(summarySheet, cell, val)
			col++
		}
		setMissingCell(security.SanitizeExcelCell(mr.StudentNo))
		setMissingCell(security.SanitizeExcelCell(mr.StudentName))
		if hasGradeOrClass {
			setMissingCell(security.SanitizeExcelCell(mr.Grade))
			setMissingCell(security.SanitizeExcelCell(mr.ClassName))
		}
		for range questions {
			setMissingCell("缺交")
		}
		setMissingCell("缺交")
		setMissingCell("缺交")
		setMissingCell("未提交(缺交)")
		setMissingCell(security.SanitizeExcelCell(mr.Note))
	}

	// 若存在缺交学生，额外生成独立的「缺交名单」Sheet 便于教师快速催交核对
	if len(missingRoster) > 0 {
		const missingSheet = "缺交名单"
		if _, err := f.NewSheet(missingSheet); err == nil {
			missingHeaders := []string{"学号", "姓名", "状态", "备注"}
			if hasGradeOrClass {
				missingHeaders = []string{"学号", "姓名", "年级", "班级", "状态", "备注"}
			}
			for colIdx, h := range missingHeaders {
				cell, _ := excelize.CoordinatesToCellName(colIdx+1, 1)
				_ = f.SetCellValue(missingSheet, cell, security.SanitizeExcelCell(h))
				_ = f.SetCellStyle(missingSheet, cell, cell, headerStyle)
			}
			for mIdx, mr := range missingRoster {
				rowNum := 2 + mIdx
				vals := []any{
					security.SanitizeExcelCell(mr.StudentNo),
					security.SanitizeExcelCell(mr.StudentName),
					"未提交(缺交)",
					security.SanitizeExcelCell(mr.Note),
				}
				if hasGradeOrClass {
					vals = []any{
						security.SanitizeExcelCell(mr.StudentNo),
						security.SanitizeExcelCell(mr.StudentName),
						security.SanitizeExcelCell(mr.Grade),
						security.SanitizeExcelCell(mr.ClassName),
						"未提交(缺交)",
						security.SanitizeExcelCell(mr.Note),
					}
				}
				for cIdx, v := range vals {
					cell, _ := excelize.CoordinatesToCellName(cIdx+1, rowNum)
					_ = f.SetCellValue(missingSheet, cell, v)
				}
			}
		}
	}

	// Sheet 2: 分题明细
	detailHeaders := []string{"题号", "题目与能力分级", "满分", "班级平均分", "平均得分率", "课堂讲评建议"}
	for colIdx, h := range detailHeaders {
		cell, _ := excelize.CoordinatesToCellName(colIdx+1, 1)
		_ = f.SetCellValue(detailSheet, cell, security.SanitizeExcelCell(h))
		_ = f.SetCellStyle(detailSheet, cell, cell, headerStyle)
	}

	for idx, q := range questions {
		rowNum := 2 + idx
		cnt := qCnt[q.ID]
		var avgVal any = "--"
		var rateVal any = "--"
		advice := "暂无已评数据"
		if cnt > 0 {
			avg := qSum[q.ID] / float64(cnt)
			rate := 0.0
			if q.MaxScore > 0 {
				rate = (avg / q.MaxScore) * 100.0
			}
			avgVal = math.Round(avg*100) / 100
			rateVal = fmt.Sprintf("%.1f%%", rate)
			advice = "掌握良好"
			if rate < 70.0 {
				advice = "重点板书精讲"
			} else if rate < 85.0 {
				advice = "易错点辨析"
			}
		}

		rowVals := []any{
			security.SanitizeExcelCell(q.QuestionNo),
			security.SanitizeExcelCell(fmt.Sprintf("%s [%s]", q.Title, q.CapabilityTier)),
			q.MaxScore,
			avgVal,
			rateVal,
			advice,
		}
		for cIdx, v := range rowVals {
			cell, _ := excelize.CoordinatesToCellName(cIdx+1, rowNum)
			_ = f.SetCellValue(detailSheet, cell, v)
		}
	}

	// 若存在年级 / 班级分类，追加「年级班级对比」Sheet 汇总各班提交、终审与均分
	if hasGradeOrClass {
		type classStat struct {
			grade      string
			className  string
			rosterCnt  int
			submitted  int
			confirmed  int
			scoreSum   float64
			scoreCnt   int
		}
		buckets := make(map[string]*classStat)
		getBucket := func(grade, className string) *classStat {
			g := strings.TrimSpace(grade)
			if g == "" {
				g = "未分年级"
			}
			c := strings.TrimSpace(className)
			if c == "" {
				c = "未分班"
			}
			key := g + "\x00" + c
			b, ok := buckets[key]
			if !ok {
				b = &classStat{grade: g, className: c}
				buckets[key] = b
			}
			return b
		}
		for _, r := range roster {
			if strings.TrimSpace(r.StudentNo) == "" {
				continue
			}
			getBucket(r.Grade, r.ClassName).rosterCnt++
		}
		for _, sub := range subs {
			entry := rosterByNo[strings.ToLower(strings.TrimSpace(sub.StudentNo))]
			b := getBucket(entry.Grade, entry.ClassName)
			b.submitted++
			if sub.ReviewStatus == model.StatusTeacherConfirmed {
				b.confirmed++
				if sub.FinalTotal != nil {
					b.scoreSum += *sub.FinalTotal
					b.scoreCnt++
				}
			} else if !official && sub.ReviewStatus == model.StatusAIDraft {
				b.scoreSum += sub.AIDraftTotal
				b.scoreCnt++
			}
		}
		if len(buckets) > 0 {
			const compareSheet = "年级班级对比"
			if _, err := f.NewSheet(compareSheet); err == nil {
				compareHeaders := []string{"年级", "班级", "名单人数", "已提交", "已终审", "班级均分"}
				for colIdx, h := range compareHeaders {
					cell, _ := excelize.CoordinatesToCellName(colIdx+1, 1)
					_ = f.SetCellValue(compareSheet, cell, security.SanitizeExcelCell(h))
					_ = f.SetCellStyle(compareSheet, cell, cell, headerStyle)
				}
				rows := make([]*classStat, 0, len(buckets))
				for _, b := range buckets {
					rows = append(rows, b)
				}
				sort.Slice(rows, func(i, j int) bool {
					if rows[i].grade != rows[j].grade {
						return rows[i].grade < rows[j].grade
					}
					return rows[i].className < rows[j].className
				})
				for idx, b := range rows {
					rowNum := 2 + idx
					var avgVal any = "--"
					if b.scoreCnt > 0 {
						avgVal = math.Round((b.scoreSum/float64(b.scoreCnt))*10) / 10
					}
					vals := []any{
						security.SanitizeExcelCell(b.grade),
						security.SanitizeExcelCell(b.className),
						b.rosterCnt,
						b.submitted,
						b.confirmed,
						avgVal,
					}
					for cIdx, v := range vals {
						cell, _ := excelize.CoordinatesToCellName(cIdx+1, rowNum)
						_ = f.SetCellValue(compareSheet, cell, v)
					}
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, "", fmt.Errorf("导出 Excel 失败：%w", err)
	}

	suffix := "draft"
	if official {
		suffix = "official"
	}
	filename := fmt.Sprintf("smartgrader_assignment_%d_%s.xlsx", assignmentID, suffix)
	return buf.Bytes(), filename, nil
}

func loadAllSubmissions(conn *sql.DB, assignmentID int64) ([]model.Submission, error) {
	rows, err := conn.Query(
		`SELECT id, assignment_id, student_no, student_name, review_status,
		        ai_draft_total, final_total, teacher_comment
		   FROM submissions
		  WHERE assignment_id = ?
		  ORDER BY student_no ASC, id ASC`,
		assignmentID,
	)
	if err != nil {
		return nil, fmt.Errorf("query submissions: %w", err)
	}
	defer rows.Close()

	var out []model.Submission
	for rows.Next() {
		var s model.Submission
		var finalTotal sql.NullFloat64
		if err := rows.Scan(
			&s.ID, &s.AssignmentID, &s.StudentNo, &s.StudentName, &s.ReviewStatus,
			&s.AIDraftTotal, &finalTotal, &s.TeacherComment,
		); err != nil {
			return nil, fmt.Errorf("scan submission: %w", err)
		}
		if finalTotal.Valid {
			v := finalTotal.Float64
			s.FinalTotal = &v
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func loadGradesByAssignment(conn *sql.DB, assignmentID int64) (map[int64]map[int64]model.SubmissionQuestionGrade, error) {
	rows, err := conn.Query(
		`SELECT g.id, g.submission_id, g.question_id, g.ai_draft_score, g.final_score, g.feedback
		   FROM submission_question_grades g
		   JOIN submissions s ON s.id = g.submission_id
		  WHERE s.assignment_id = ?`,
		assignmentID,
	)
	if err != nil {
		return nil, fmt.Errorf("query grades: %w", err)
	}
	defer rows.Close()

	res := make(map[int64]map[int64]model.SubmissionQuestionGrade)
	for rows.Next() {
		var g model.SubmissionQuestionGrade
		var finalScore sql.NullFloat64
		if err := rows.Scan(&g.ID, &g.SubmissionID, &g.QuestionID, &g.AIDraftScore, &finalScore, &g.Feedback); err != nil {
			return nil, fmt.Errorf("scan grade: %w", err)
		}
		if finalScore.Valid {
			v := finalScore.Float64
			g.FinalScore = &v
		}
		if res[g.SubmissionID] == nil {
			res[g.SubmissionID] = make(map[int64]model.SubmissionQuestionGrade)
		}
		res[g.SubmissionID][g.QuestionID] = g
	}
	return res, rows.Err()
}
