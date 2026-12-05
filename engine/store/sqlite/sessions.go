package sqlite

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// sessions 是会话仓库（E.07.06）：全文在 doc，pinned、updated_at、deleted_at、title 是冗余列。
type sessions struct{ s *sqlStore }

func (s *sqlStore) Sessions() store.SessionRepo { return sessions{s} }

// getSession 取一条会话（含已软删除的）；不存在：ErrNotFound；解码失败带会话 ID。
func getSession(ctx context.Context, q querier, id string) (gen.Session, error) {
	v, err := one[gen.Session](ctx, q, `SELECT doc FROM hx_sessions WHERE id = ?`, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return v, fmt.Errorf("store: 会话 %s：%w", id, err)
	}
	return v, err
}

func sessPinned(v gen.Session) bool { return v.Pinned != nil && *v.Pinned }

// putSession 写全文和四个冗余列；insert 为 false 时按 id 覆盖。
func putSession(ctx context.Context, q querier, v gen.Session, insert bool) error {
	doc, err := enc(v)
	if err != nil {
		return err
	}
	var deleted any
	if v.DeletedAt != nil {
		deleted = fmtTime(v.DeletedAt.Time)
	}
	if insert {
		_, err = q.ExecContext(ctx, `INSERT INTO hx_sessions (id, pinned, updated_at, deleted_at, title, doc) VALUES (?, ?, ?, ?, ?, ?)`,
			string(v.ID), boolInt(sessPinned(v)), fmtTime(v.UpdatedAt.Time), deleted, v.Title, doc)
	} else {
		_, err = q.ExecContext(ctx, `UPDATE hx_sessions SET pinned = ?, updated_at = ?, deleted_at = ?, title = ?, doc = ? WHERE id = ?`,
			boolInt(sessPinned(v)), fmtTime(v.UpdatedAt.Time), deleted, v.Title, doc, string(v.ID))
	}
	return wrap(err)
}

// encodeSessCursor 编码 (pinned, updated_at, id)；格式与 memstore/sessions.go 相同（K405）。
func encodeSessCursor(pinned bool, at time.Time, id string) string {
	p := "0"
	if pinned {
		p = "1"
	}
	return base64.RawURLEncoding.EncodeToString([]byte(p + "|" + strconv.FormatInt(at.UnixMilli(), 10) + "|" + id))
}

func decodeSessCursor(c string) (pinned bool, at time.Time, id string, err error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return false, at, "", store.ErrBadCursor
	}
	parts := strings.SplitN(string(b), "|", 3)
	if len(parts) != 3 || (parts[0] != "0" && parts[0] != "1") || parts[2] == "" {
		return false, at, "", store.ErrBadCursor
	}
	ms, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false, at, "", store.ErrBadCursor
	}
	return parts[0] == "1", time.UnixMilli(ms).UTC(), parts[2], nil
}

func (r sessions) Create(ctx context.Context, s gen.Session, at time.Time) (gen.Session, error) {
	if s.ID == "" {
		return gen.Session{}, errors.New("store: 会话 ID 为空")
	}
	s.CreatedAt, s.UpdatedAt, s.DeletedAt = gen.Timestamp{Time: at.UTC()}, gen.Timestamp{Time: at.UTC()}, nil
	var out gen.Session
	err := r.s.write(ctx, func(q querier) error {
		dup, err := exists(ctx, q, `SELECT 1 FROM hx_sessions WHERE id = ?`, string(s.ID))
		if err != nil {
			return err
		}
		if dup {
			return fmt.Errorf("%w：会话 %s 已存在", store.ErrConflict, s.ID)
		}
		if err := putSession(ctx, q, s, true); err != nil {
			return err
		}
		out, err = getSession(ctx, q, string(s.ID))
		return err
	})
	if err != nil {
		return gen.Session{}, err
	}
	return out, nil
}

func (r sessions) Get(ctx context.Context, id string) (v gen.Session, err error) {
	err = r.s.read(ctx, func(q querier) error {
		v, err = getSession(ctx, q, id)
		if err == nil && v.DeletedAt != nil {
			v, err = gen.Session{}, store.ErrNotFound
		}
		return err
	})
	return v, err
}

func (r sessions) List(ctx context.Context, qy store.SessionQuery) (p store.Page[gen.Session], err error) {
	limit := store.ClampLimit(qy.Limit)
	where, args := "", []any{}
	if qy.Cursor != "" {
		pin, at, cid, err := decodeSessCursor(qy.Cursor)
		if err != nil {
			return p, err
		}
		t := fmtTime(at)
		where += ` AND (pinned < ? OR (pinned = ? AND (updated_at < ? OR (updated_at = ? AND id < ?))))`
		args = append(args, boolInt(pin), boolInt(pin), t, t, cid)
	}
	if qy.Q != "" {
		where += ` AND instr(lower(title), lower(?)) > 0`
		args = append(args, qy.Q)
	}
	err = r.s.read(ctx, func(q querier) error {
		items, err := many[gen.Session](ctx, q, `SELECT doc FROM hx_sessions WHERE deleted_at IS NULL`+where+` ORDER BY pinned DESC, updated_at DESC, id DESC LIMIT ?`,
			append(args, limit+1)...)
		if err != nil {
			return fmt.Errorf("store: 会话列表：%w", err)
		}
		if len(items) > limit {
			items = items[:limit]
			last := items[limit-1]
			p.NextCursor = encodeSessCursor(sessPinned(last), last.UpdatedAt.Time, string(last.ID))
		}
		p.Items = items
		return nil
	})
	return p, err
}

func (r sessions) Put(ctx context.Context, s gen.Session, at time.Time) error {
	return r.s.write(ctx, func(q querier) error {
		cur, err := getSession(ctx, q, string(s.ID))
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return store.ErrNotFound
		}
		s.ID, s.CreatedAt, s.DeletedAt, s.UpdatedAt = cur.ID, cur.CreatedAt, cur.DeletedAt, gen.Timestamp{Time: at.UTC()}
		return putSession(ctx, q, s, false)
	})
}

func (r sessions) SoftDelete(ctx context.Context, id string, at time.Time) error {
	return r.s.write(ctx, func(q querier) error {
		cur, err := getSession(ctx, q, id)
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return nil
		}
		t := gen.Timestamp{Time: at.UTC()}
		cur.DeletedAt, cur.UpdatedAt = &t, t
		return putSession(ctx, q, cur, false)
	})
}
