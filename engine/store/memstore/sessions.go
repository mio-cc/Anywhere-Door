package memstore

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mio-cc/anywhere-door/engine/store"
	"github.com/mio-cc/anywhere-door/gen"
)

// sessions 是会话仓库（E.07.06）。
type sessions struct{ s *memStore }

func (s *memStore) Sessions() store.SessionRepo { return sessions{s} }

// session 取一条会话（含已软删除的）；不存在：ErrNotFound。
func (d *data) session(id string) (gen.Session, error) {
	b, ok := d.sessions[id]
	if !ok {
		return gen.Session{}, store.ErrNotFound
	}
	v, err := dec[gen.Session](b)
	if err != nil {
		return v, fmt.Errorf("store: 会话 %s：%w", id, err)
	}
	return v, nil
}

func (d *data) putSession(v gen.Session) error {
	b, err := enc(v)
	if err == nil {
		d.sessions[string(v.ID)] = b
	}
	return err
}

func isPinned(v gen.Session) bool { return v.Pinned != nil && *v.Pinned }

// sessKey 是会话列表的排序键：置顶在前，其余 updated_at 倒序，同时间 id 倒序。
type sessKey struct {
	pinned bool
	at     time.Time
	id     string
}

func keyOf(v gen.Session) sessKey {
	return sessKey{pinned: isPinned(v), at: v.UpdatedAt.Time.UTC().Truncate(time.Millisecond), id: string(v.ID)}
}

// after：a 排在 b 之后。
func (a sessKey) after(b sessKey) bool {
	if a.pinned != b.pinned {
		return !a.pinned
	}
	if !a.at.Equal(b.at) {
		return a.at.Before(b.at)
	}
	return a.id < b.id
}

// encodeSessCursor 编码 (pinned, updated_at, id)；格式与 sqlite/sessions.go 相同（K405）。
func encodeSessCursor(k sessKey) string {
	p := "0"
	if k.pinned {
		p = "1"
	}
	return base64.RawURLEncoding.EncodeToString([]byte(p + "|" + strconv.FormatInt(k.at.UnixMilli(), 10) + "|" + k.id))
}

func decodeSessCursor(c string) (sessKey, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return sessKey{}, store.ErrBadCursor
	}
	parts := strings.SplitN(string(b), "|", 3)
	if len(parts) != 3 || (parts[0] != "0" && parts[0] != "1") || parts[2] == "" {
		return sessKey{}, store.ErrBadCursor
	}
	ms, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return sessKey{}, store.ErrBadCursor
	}
	return sessKey{pinned: parts[0] == "1", at: time.UnixMilli(ms).UTC(), id: parts[2]}, nil
}

func (r sessions) Create(ctx context.Context, s gen.Session, at time.Time) (out gen.Session, err error) {
	if s.ID == "" {
		return gen.Session{}, errors.New("store: 会话 ID 为空")
	}
	err = r.s.write(func(d *data) error {
		if _, ok := d.sessions[string(s.ID)]; ok {
			return fmt.Errorf("%w：会话 %s 已存在", store.ErrConflict, s.ID)
		}
		s.CreatedAt, s.UpdatedAt, s.DeletedAt = ts(at), ts(at), nil
		if err := d.putSession(s); err != nil {
			return err
		}
		out, err = d.session(string(s.ID))
		return err
	})
	if err != nil {
		return gen.Session{}, err
	}
	return out, nil
}

func (r sessions) Get(ctx context.Context, id string) (v gen.Session, err error) {
	err = r.s.read(func(d *data) error {
		v, err = d.session(id)
		if err == nil && v.DeletedAt != nil {
			v, err = gen.Session{}, store.ErrNotFound
		}
		return err
	})
	return v, err
}

func (r sessions) List(ctx context.Context, q store.SessionQuery) (p store.Page[gen.Session], err error) {
	var start *sessKey
	if q.Cursor != "" {
		k, err := decodeSessCursor(q.Cursor)
		if err != nil {
			return p, err
		}
		start = &k
	}
	needle := strings.ToLower(q.Q)
	err = r.s.read(func(d *data) error {
		items := []gen.Session{}
		for id := range d.sessions {
			v, err := d.session(id)
			if err != nil {
				return err
			}
			if v.DeletedAt != nil || (needle != "" && !strings.Contains(strings.ToLower(v.Title), needle)) {
				continue
			}
			if start != nil && !keyOf(v).after(*start) {
				continue
			}
			items = append(items, v)
		}
		sort.Slice(items, func(i, j int) bool { return keyOf(items[j]).after(keyOf(items[i])) })
		limit := store.ClampLimit(q.Limit)
		if len(items) > limit {
			items = items[:limit]
			p.NextCursor = encodeSessCursor(keyOf(items[limit-1]))
		}
		p.Items = items
		return nil
	})
	return p, err
}

func (r sessions) Put(ctx context.Context, s gen.Session, at time.Time) error {
	return r.s.write(func(d *data) error {
		cur, err := d.session(string(s.ID))
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return store.ErrNotFound
		}
		s.ID, s.CreatedAt, s.DeletedAt, s.UpdatedAt = cur.ID, cur.CreatedAt, cur.DeletedAt, ts(at)
		return d.putSession(s)
	})
}

func (r sessions) SoftDelete(ctx context.Context, id string, at time.Time) error {
	return r.s.write(func(d *data) error {
		cur, err := d.session(id)
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return nil
		}
		t := ts(at)
		cur.DeletedAt, cur.UpdatedAt = &t, t
		return d.putSession(cur)
	})
}
