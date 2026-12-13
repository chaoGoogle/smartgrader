package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Open opens a SQLite database from a SQLAlchemy-compatible URL (e.g. sqlite:///./data/smartgrader.db,
// sqlite:///F:/path/to.db, or :memory:), applies concurrency/integrity PRAGMAs, and runs Migrate.
func Open(databaseURL string) (*sql.DB, error) {
	dsn := normalizeSQLiteDSN(databaseURL)
	if dsn != ":memory:" && !strings.HasPrefix(dsn, "file::memory:") {
		fsPath := dsn
		if idx := strings.IndexByte(fsPath, '?'); idx >= 0 {
			fsPath = fsPath[:idx]
		}
		fsPath = strings.TrimPrefix(fsPath, "file:")
		dir := filepath.Dir(filepath.FromSlash(fsPath))
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create database directory %q: %w", dir, err)
			}
		}
	}

	openDSN := dsn
	isMemory := dsn == ":memory:" || strings.HasPrefix(dsn, "file::memory:")
	if !isMemory {
		// 通过 DSN _pragma 参数确保连接池中的每一个连接都自动启用 foreign_keys=ON / WAL / busy_timeout=15000 / temp_store / cache_size
		sep := "?"
		if strings.Contains(openDSN, "?") {
			sep = "&"
		}
		openDSN = openDSN + sep +
			"_pragma=journal_mode(WAL)" +
			"&_pragma=synchronous(NORMAL)" +
			"&_pragma=foreign_keys(1)" +
			"&_pragma=busy_timeout(15000)" +
			"&_pragma=temp_store(MEMORY)" +
			"&_pragma=cache_size(-32000)" +
			"&_txlock=immediate"
	}

	conn, err := sql.Open("sqlite", openDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", dsn, err)
	}

	// SQLite WAL 模式支持多读单写并发：文件库放开读并发连接池（配合 15s busy_timeout），
	// :memory: 库保持单连接以共享同一内存数据库实例。
	if isMemory {
		conn.SetMaxOpenConns(1)
	} else {
		conn.SetMaxOpenConns(4)
		conn.SetMaxIdleConns(4)
	}

	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=15000;",
		"PRAGMA temp_store=MEMORY;",
		"PRAGMA cache_size=-32000;",
	}
	for _, p := range pragmas {
		if _, err := conn.Exec(p); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("apply %s: %w", p, err)
		}
	}

	if err := Migrate(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}

	return conn, nil
}

func normalizeSQLiteDSN(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == ":memory:" {
		return ":memory:"
	}
	for _, prefix := range []string{"sqlite+pysqlite:///", "sqlite:///"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimPrefix(s, prefix)
			break
		}
	}
	if s == "" || s == ":memory:" {
		return ":memory:"
	}
	return filepath.FromSlash(s)
}

// Migrate creates all 7 SmartGrader tables, foreign keys, unique constraints, and indexes idempotently.
func Migrate(conn *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS teacher_users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			display_name TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'teacher',
			is_active INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS ix_teacher_users_username ON teacher_users (username);`,

		`CREATE TABLE IF NOT EXISTS system_settings (
			key TEXT PRIMARY KEY,
			value_json TEXT NOT NULL DEFAULT '{}',
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,

		`CREATE TABLE IF NOT EXISTS image_assets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			sha256 TEXT NOT NULL UNIQUE,
			original_filename TEXT NOT NULL,
			original_size_bytes INTEGER NOT NULL,
			archive_size_bytes INTEGER NOT NULL,
			width INTEGER NOT NULL,
			height INTEGER NOT NULL,
			archive_path TEXT NOT NULL,
			ocr_path TEXT NOT NULL,
			preview_path TEXT NOT NULL,
			thumb_path TEXT NOT NULL,
			allowed_owner_ids_json TEXT NOT NULL DEFAULT '[]',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS ix_image_assets_sha256 ON image_assets (sha256);`,

		`CREATE TABLE IF NOT EXISTS assignments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_id INTEGER NULL REFERENCES teacher_users(id),
			title TEXT NOT NULL,
			course_name TEXT NOT NULL DEFAULT '计算机组成原理 (408)',
			total_score REAL NOT NULL DEFAULT 100.0,
			roster_json TEXT NOT NULL DEFAULT '[]',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS ix_assignments_owner_id ON assignments (owner_id);`,

		`CREATE TABLE IF NOT EXISTS assignment_questions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			assignment_id INTEGER NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
			order_index INTEGER NOT NULL DEFAULT 1,
			question_no TEXT NOT NULL,
			title TEXT NOT NULL,
			capability_tier TEXT NOT NULL DEFAULT 'L1_TEXT',
			max_score REAL NOT NULL DEFAULT 20.0,
			reference_image_id INTEGER NULL REFERENCES image_assets(id),
			diagram_as_scoring_point INTEGER NOT NULL DEFAULT 1,
			verifier_plugin TEXT NULL,
			verifier_params_json TEXT NOT NULL DEFAULT '{}',
			checklist_items_json TEXT NOT NULL DEFAULT '[]',
			rubric_flags_json TEXT NOT NULL DEFAULT '{}',
			custom_prompt TEXT NOT NULL DEFAULT '',
			standard_answer TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS ix_assignment_questions_assignment_id ON assignment_questions (assignment_id);`,

		`CREATE TABLE IF NOT EXISTS submissions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			assignment_id INTEGER NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
			student_no TEXT NOT NULL,
			student_name TEXT NOT NULL,
			page_image_ids_json TEXT NOT NULL DEFAULT '[]',
			review_status TEXT NOT NULL DEFAULT 'pending_ocr',
			priority_score REAL NOT NULL DEFAULT 0.0,
			priority_tags_json TEXT NOT NULL DEFAULT '[]',
			ai_draft_total REAL NOT NULL DEFAULT 0.0,
			final_total REAL NULL,
			teacher_comment TEXT NOT NULL DEFAULT '',
			confirmed_at DATETIME NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			CONSTRAINT uq_assignment_student UNIQUE (assignment_id, student_no)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_submissions_assignment_id ON submissions (assignment_id);`,
		`CREATE INDEX IF NOT EXISTS ix_submissions_review_status ON submissions (review_status);`,
		`CREATE INDEX IF NOT EXISTS ix_submissions_asg_queue ON submissions (assignment_id, review_status, priority_score DESC, id ASC);`,

		`CREATE TABLE IF NOT EXISTS submission_question_grades (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			submission_id INTEGER NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
			question_id INTEGER NOT NULL REFERENCES assignment_questions(id) ON DELETE CASCADE,
			extracted_content_json TEXT NOT NULL DEFAULT '{}',
			verifier_diff_json TEXT NOT NULL DEFAULT '{}',
			checklist_state_json TEXT NOT NULL DEFAULT '[]',
			cropped_diagram_path TEXT NULL,
			ai_draft_score REAL NOT NULL DEFAULT 0.0,
			final_score REAL NULL,
			needs_attention INTEGER NOT NULL DEFAULT 0,
			attention_reason TEXT NOT NULL DEFAULT '',
			feedback TEXT NOT NULL DEFAULT '',
			teacher_adjusted INTEGER NOT NULL DEFAULT 0,
			question_page_index INTEGER NULL,
			CONSTRAINT uq_submission_question UNIQUE (submission_id, question_id)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_submission_question_grades_submission_id ON submission_question_grades (submission_id);`,
		`CREATE INDEX IF NOT EXISTS ix_submission_question_grades_question_id ON submission_question_grades (question_id);`,

		`CREATE TABLE IF NOT EXISTS ocr_cache (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			image_asset_id INTEGER NOT NULL REFERENCES image_assets(id) ON DELETE CASCADE,
			model_name TEXT NOT NULL DEFAULT '',
			ocr_prompt_hash TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			CONSTRAINT uq_ocr_cache_key UNIQUE (image_asset_id, model_name, ocr_prompt_hash)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_ocr_cache_asset_id ON ocr_cache (image_asset_id);`,
	}

	for _, stmt := range stmts {
		if _, err := conn.Exec(stmt); err != nil {
			return fmt.Errorf("exec migration statement: %w", err)
		}
	}

	// 幂等补列：旧库 submission_question_grades 缺 question_page_index（题-页绑定）
	gcols, gerr := conn.Query(`PRAGMA table_info(submission_question_grades)`)
	if gerr != nil {
		return fmt.Errorf("pragma table_info(submission_question_grades): %w", gerr)
	}
	hasPageIdx := false
	for gcols.Next() {
		var cid, notnull, pk int
		var name string
		var typ string
		var dflt any
		if scanErr := gcols.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); scanErr == nil && name == "question_page_index" {
			hasPageIdx = true
		}
	}
	gcolsErr := gcols.Err()
	gcols.Close()
	if gcolsErr != nil {
		return fmt.Errorf("iterate table_info(submission_question_grades): %w", gcolsErr)
	}
	if !hasPageIdx {
		if _, aerr := conn.Exec(`ALTER TABLE submission_question_grades ADD COLUMN question_page_index INTEGER NULL`); aerr != nil {
			return fmt.Errorf("alter submission_question_grades: %w", aerr)
		}
	}

	// 幂等补列：旧库 assignment_questions 缺 standard_answer（标准答案）与 rubric_flags_json（题型/评阅标记）
	cols, err := conn.Query(`PRAGMA table_info(assignment_questions)`)
	if err != nil {
		return fmt.Errorf("pragma table_info(assignment_questions): %w", err)
	}
	hasStandard := false
	hasRubricFlags := false
	for cols.Next() {
		var cid, notnull, pk int
		var name string
		var typ string
		var dflt any
		if scanErr := cols.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); scanErr == nil {
			switch name {
			case "standard_answer":
				hasStandard = true
			case "rubric_flags_json":
				hasRubricFlags = true
			}
		}
	}
	colsErr := cols.Err()
	cols.Close()
	if colsErr != nil {
		return fmt.Errorf("iterate table_info(assignment_questions): %w", colsErr)
	}
	if !hasStandard {
		if _, err := conn.Exec(`ALTER TABLE assignment_questions ADD COLUMN standard_answer TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("alter assignment_questions(standard_answer): %w", err)
		}
	}
	if !hasRubricFlags {
		if _, err := conn.Exec(`ALTER TABLE assignment_questions ADD COLUMN rubric_flags_json TEXT NOT NULL DEFAULT '{}'`); err != nil {
			return fmt.Errorf("alter assignment_questions(rubric_flags_json): %w", err)
		}
	}
	return nil
}
