package store

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"jove.run/jove/internal/api"
)

const day = 24 * time.Hour

// Insights summarizes the work in owner's projects (or just project, if
// given) over the last `days` days. Days are calendar days in the time zone
// tzOffset minutes east of UTC, so "today" matches the viewer's.
func (s *Store) Insights(ctx context.Context, actor User, owner, project string, days, tzOffset int) (api.Insights, error) {
	days = min(max(days, 1), 365)
	tzOffset = min(max(tzOffset, -14*60), 14*60)

	filter, args, err := s.insightsScope(ctx, actor, owner, project)
	if err != nil {
		return api.Insights{}, err
	}
	now := s.now().UTC()
	tz := time.Duration(tzOffset) * time.Minute
	today := now.Add(tz).Truncate(day) // local midnight, expressed as a UTC instant shifted by tz
	start := today.Add(-time.Duration(days-1) * day)
	since := start.Add(-tz).UnixMilli()
	tzMS := tz.Milliseconds()

	in := api.Insights{
		From:     msTime(since),
		To:       msTime(now.UnixMilli()),
		Days:     days,
		People:   []api.PersonStats{},
		Runners:  []api.RunnerStats{},
		Projects: []api.ProjectStats{},
	}
	q := func(query string, extra ...any) (*sql.Rows, error) {
		return s.db.QueryContext(ctx, query, append(append([]any{}, extra...), args...)...)
	}

	// Attempts per runner, started in range.
	rows, err := q(`
		SELECT ru.handle, ru.handle || '/' || r.name, r.agent, r.last_seen_at, r.polling_since IS NOT NULL,
		       COUNT(*),
		       SUM(a.outcome = 'succeeded'), SUM(a.outcome = 'failed'), SUM(a.outcome = 'expired'),
		       SUM(a.outcome = 'released'), SUM(a.outcome = 'running'),
		       SUM(COALESCE(a.ended_at, ?) - a.started_at)
		FROM task_attempts a
		JOIN tasks t ON t.id = a.task_id
		JOIN projects p ON p.id = t.project_id
		JOIN runners r ON r.id = a.runner_id
		JOIN owners ru ON ru.id = r.user_id
		WHERE a.started_at >= ? AND `+filter+`
		GROUP BY r.id`, now.UnixMilli(), since)
	if err != nil {
		return api.Insights{}, err
	}
	people := map[string]*api.PersonStats{}
	person := func(handle string) *api.PersonStats {
		if people[handle] == nil {
			people[handle] = &api.PersonStats{Handle: handle}
		}
		return people[handle]
	}
	for rows.Next() {
		var r api.RunnerStats
		var handle string
		var seen sql.NullInt64
		var polling bool
		if err := rows.Scan(&handle, &r.Name, &r.Agent, &seen, &polling, &r.Claimed,
			&r.Completed, &r.Failed, &r.Expired, &r.Released, &r.Running, &r.AgentTimeMS); err != nil {
			rows.Close()
			return api.Insights{}, err
		}
		r.Online = polling
		if seen.Valid {
			t := msTime(seen.Int64)
			r.LastSeenAt = &t
			r.Online = r.Online || now.Sub(t) < s.onlineWindow
		}
		in.Runners = append(in.Runners, r)

		p := person(handle)
		p.Runners++
		p.Claimed += r.Claimed
		p.Completed += r.Completed
		p.Failed += r.Failed
		p.Expired += r.Expired
		p.Released += r.Released
		p.AgentTimeMS += r.AgentTimeMS

		t := &in.Totals
		t.Claimed += r.Claimed
		t.Completed += r.Completed
		t.Failed += r.Failed
		t.Expired += r.Expired
		t.Released += r.Released
		t.AgentTimeMS += r.AgentTimeMS
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return api.Insights{}, err
	}

	// Tasks each person asked for.
	rows, err = q(`
		SELECT u.handle, COUNT(*)
		FROM tasks t JOIN projects p ON p.id = t.project_id JOIN owners u ON u.id = t.created_by
		WHERE t.created_at >= ? AND `+filter+`
		GROUP BY u.handle`, since)
	if err != nil {
		return api.Insights{}, err
	}
	for rows.Next() {
		var handle string
		var n int
		if err := rows.Scan(&handle, &n); err != nil {
			rows.Close()
			return api.Insights{}, err
		}
		person(handle).Requested = n
		in.Totals.Created += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return api.Insights{}, err
	}
	for _, p := range people {
		in.People = append(in.People, *p)
	}
	sort.Slice(in.People, func(i, j int) bool {
		a, b := in.People[i], in.People[j]
		if a.Completed != b.Completed {
			return a.Completed > b.Completed
		}
		if a.Claimed != b.Claimed {
			return a.Claimed > b.Claimed
		}
		return a.Handle < b.Handle
	})
	sort.Slice(in.Runners, func(i, j int) bool {
		if in.Runners[i].Completed != in.Runners[j].Completed {
			return in.Runners[i].Completed > in.Runners[j].Completed
		}
		return in.Runners[i].Name < in.Runners[j].Name
	})

	// Per project.
	rows, err = q(`
		SELECT po.handle || '/' || p.name,
		       (SELECT COUNT(*) FROM tasks t WHERE t.project_id = p.id AND t.created_at >= ?),
		       (SELECT COUNT(*) FROM task_attempts a JOIN tasks t ON t.id = a.task_id
		         WHERE t.project_id = p.id AND a.outcome = 'succeeded' AND a.ended_at >= ?),
		       (SELECT COUNT(*) FROM task_attempts a JOIN tasks t ON t.id = a.task_id
		         WHERE t.project_id = p.id AND a.outcome = 'failed' AND a.ended_at >= ?),
		       (SELECT COUNT(*) FROM tasks t WHERE t.project_id = p.id AND t.status IN ('queued', 'running', 'review'))
		FROM projects p JOIN owners po ON po.id = p.owner_id
		WHERE `+filter+`
		ORDER BY p.name`, since, since, since)
	if err != nil {
		return api.Insights{}, err
	}
	for rows.Next() {
		var p api.ProjectStats
		if err := rows.Scan(&p.Project, &p.Created, &p.Completed, &p.Failed, &p.Open); err != nil {
			rows.Close()
			return api.Insights{}, err
		}
		in.Projects = append(in.Projects, p)
		in.Totals.OpenNow += p.Open
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return api.Insights{}, err
	}

	// Daily buckets, zero-filled.
	in.Daily = make([]api.DayStats, days)
	for i := range in.Daily {
		in.Daily[i].Day = start.Add(time.Duration(i) * day).Format("2006-01-02")
	}
	startIdx := start.UnixMilli() / day.Milliseconds()
	bucket := func(d int64) *api.DayStats {
		i := d - startIdx
		if i < 0 || i >= int64(days) {
			return nil
		}
		return &in.Daily[i]
	}
	rows, err = q(`
		SELECT (a.ended_at + ?) / 86400000, SUM(a.outcome = 'succeeded'), SUM(a.outcome = 'failed')
		FROM task_attempts a JOIN tasks t ON t.id = a.task_id JOIN projects p ON p.id = t.project_id
		WHERE a.ended_at >= ? AND a.outcome IN ('succeeded', 'failed') AND `+filter+`
		GROUP BY 1`, tzMS, since)
	if err != nil {
		return api.Insights{}, err
	}
	for rows.Next() {
		var d int64
		var completed, failed int
		if err := rows.Scan(&d, &completed, &failed); err != nil {
			rows.Close()
			return api.Insights{}, err
		}
		if b := bucket(d); b != nil {
			b.Completed, b.Failed = completed, failed
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return api.Insights{}, err
	}
	rows, err = q(`
		SELECT (t.created_at + ?) / 86400000, COUNT(*)
		FROM tasks t JOIN projects p ON p.id = t.project_id
		WHERE t.created_at >= ? AND `+filter+`
		GROUP BY 1`, tzMS, since)
	if err != nil {
		return api.Insights{}, err
	}
	for rows.Next() {
		var d int64
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			rows.Close()
			return api.Insights{}, err
		}
		if b := bucket(d); b != nil {
			b.Created = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return api.Insights{}, err
	}

	// Averages: how long successful attempts take, and how long tasks wait
	// for their first pickup.
	var avgDone, avgWait sql.NullFloat64
	if err := s.db.QueryRowContext(ctx, `
		SELECT AVG(a.ended_at - a.started_at)
		FROM task_attempts a JOIN tasks t ON t.id = a.task_id JOIN projects p ON p.id = t.project_id
		WHERE a.outcome = 'succeeded' AND a.ended_at >= ? AND `+filter, append([]any{since}, args...)...).Scan(&avgDone); err != nil {
		return api.Insights{}, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT AVG(a.started_at - t.created_at)
		FROM task_attempts a JOIN tasks t ON t.id = a.task_id JOIN projects p ON p.id = t.project_id
		WHERE a.number = 1 AND a.started_at >= ? AND `+filter, append([]any{since}, args...)...).Scan(&avgWait); err != nil {
		return api.Insights{}, err
	}
	in.Totals.AvgCompletionMS = int64(avgDone.Float64)
	in.Totals.AvgWaitMS = int64(avgWait.Float64)

	// Capacity right now: runners serving any of these projects.
	rows, err = q(`
		SELECT r.last_seen_at, r.polling_since IS NOT NULL
		FROM runners r
		WHERE r.id IN (SELECT rp.runner_id FROM runner_projects rp JOIN projects p ON p.id = rp.project_id WHERE ` + filter + `)`)
	if err != nil {
		return api.Insights{}, err
	}
	for rows.Next() {
		var seen sql.NullInt64
		var polling bool
		if err := rows.Scan(&seen, &polling); err != nil {
			rows.Close()
			return api.Insights{}, err
		}
		in.Totals.Runners++
		if polling || (seen.Valid && now.Sub(msTime(seen.Int64)) < s.onlineWindow) {
			in.Totals.RunnersOnline++
		}
	}
	rows.Close()
	return in, rows.Err()
}

// insightsScope returns a SQL condition on `p` (projects) limiting the
// insights to what the actor asked for and may see.
func (s *Store) insightsScope(ctx context.Context, actor User, owner, project string) (string, []any, error) {
	if project != "" {
		p, err := findProject(ctx, s.db, actor, owner, project)
		if err != nil {
			return "", nil, err
		}
		return "p.id = ?", []any{p.id}, nil
	}
	ownerID, _, err := roleIn(ctx, s.db, actor, owner)
	if err != nil {
		return "", nil, err
	}
	return "p.owner_id = ?", []any{ownerID}, nil
}
