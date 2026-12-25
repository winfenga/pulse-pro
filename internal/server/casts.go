// casts.go：Pulse Cast 服务端接入（SRS K.6 REST/WS + K.5 解析 + L.3 casts 层）。
// REST：POST /api/v1/casts（hello）、POST /casts/:id/chunks、POST /casts/:id/end、
//
//	GET /casts、GET /casts/:id（回放）、GET /casts/:id/snapshot、DELETE /casts/:id。
//
// WS：cast_hello（连接即推活跃 cast）/ cast_chunk / cast_progress / cast_end（store 广播）；
//
//	cast_ack（客户端 {castId,lastSeq} → 按 seq 增量补帧；补不上发 cast_gap「已丢弃」）。
package server

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"pulsepro/internal/cast"
)

func readBody(r *http.Request) []byte {
	b, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		if zr, err := gzip.NewReader(strings.NewReader(string(b))); err == nil {
			if out, err2 := io.ReadAll(io.LimitReader(zr, 8<<20)); err2 == nil {
				return out
			}
		}
	}
	return b
}

// handleCastsRoot：GET 列表 / POST hello。
func (s *Server) handleCastsRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var m cast.CastMeta
		if json.Unmarshal(readBody(r), &m) != nil || m.CastID == "" {
			writeJSON(w, 400, map[string]any{"status": "error", "error": "bad cast meta"})
			return
		}
		s.casts.Hello(m)
		writeJSON(w, 200, map[string]any{"status": "success", "castId": m.CastID})
	default:
		if s.casts != nil {
			writeJSON(w, 200, map[string]any{"status": "success",
				"casts": s.casts.List(), "retention": map[string]int{"keepDays": s.casts.KeepDays()}})
		} else {
			writeJSON(w, 200, map[string]any{"status": "success", "casts": []any{}, "enabled": false})
		}
	}
}

// handleCastsSub：/api/v1/casts/<id>[/chunks|/end|/snapshot]。
func (s *Server) handleCastsSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/casts/")
	if rest == "" {
		s.handleCastsRoot(w, r)
		return
	}
	parts := strings.SplitN(rest, "/", 2)
	id, sub := parts[0], ""
	if len(parts) > 1 {
		sub = parts[1]
	}
	switch {
	case sub == "chunks" && r.Method == http.MethodPost:
		var body struct {
			Frames []cast.Frame `json:"frames"`
		}
		if json.Unmarshal(readBody(r), &body) != nil {
			writeJSON(w, 400, map[string]any{"status": "error", "error": "bad chunks"})
			return
		}
		last, gf, gt := s.casts.Chunks(id, body.Frames)
		out := map[string]any{"status": "success", "lastSeq": last}
		if gf > 0 {
			out["gapFrom"], out["gapTo"] = gf, gt
		}
		writeJSON(w, 200, out)
	case sub == "end" && r.Method == http.MethodPost:
		var body struct {
			ExitCode     int   `json:"exitCode"`
			EndedAt      int64 `json:"endedAt"`
			DroppedBytes int64 `json:"droppedBytes"`
			DroppedLines int64 `json:"droppedLines"`
		}
		json.Unmarshal(readBody(r), &body)
		if body.EndedAt == 0 {
			body.EndedAt = time.Now().UnixMilli()
		}
		s.casts.End(id, body.ExitCode, body.EndedAt, body.DroppedBytes, body.DroppedLines)
		writeJSON(w, 200, map[string]any{"status": "success"})
	case sub == "snapshot" && r.Method == http.MethodGet:
		snap := s.casts.Snapshot(id)
		if snap == nil {
			writeJSON(w, 404, map[string]any{"status": "error", "error": "cast not found"})
			return
		}
		writeJSON(w, 200, map[string]any{"status": "success", "cast": snap})
	case sub == "" && r.Method == http.MethodGet:
		meta, frames, gaps, ok := s.casts.Replay(id)
		if !ok {
			writeJSON(w, 404, map[string]any{"status": "error", "error": "cast not found"})
			return
		}
		writeJSON(w, 200, map[string]any{"status": "success",
			"meta": meta, "frames": frames, "gaps": gaps, "frameCount": len(frames)})
	case sub == "" && r.Method == http.MethodDelete:
		writeJSON(w, 200, map[string]any{"status": "success", "removed": s.casts.Delete(id)})
	default:
		writeJSON(w, 405, map[string]any{"status": "error", "error": "method"})
	}
}

// castHelloFrames 连接即推最近活跃 cast（K.6：同连接/同鉴权）。
func (s *Server) castHelloFrames() [][]byte {
	if s.casts == nil {
		return nil
	}
	list := s.casts.List()
	if len(list) > 5 {
		list = list[len(list)-5:]
	}
	out := make([][]byte, 0, len(list))
	for _, c := range list {
		b, _ := json.Marshal(map[string]any{"type": "cast_hello",
			"ts": time.Now().UnixMilli(), "cast": c})
		out = append(out, b)
	}
	return out
}

// castAckReplay 客户端 {type:"cast_ack",castId,lastSeq} → 按 seq 增量补帧；
// 补不上（帧环最老 seq > lastSeq+1）→ cast_gap 明确标注「已丢弃」（K.4）。
func (s *Server) castAckReplay(c *Client, ws *wsConn, castID string, lastSeq uint64) {
	if s.casts == nil || castID == "" {
		return
	}
	meta, frames, _, ok := s.casts.Replay(castID)
	if !ok {
		return
	}
	var missing []cast.Frame
	firstSeq := uint64(0)
	if v, ok2 := meta["firstSeq"].(uint64); ok2 {
		firstSeq = v
	}
	for _, f := range frames {
		if f.Seq > lastSeq {
			missing = append(missing, f)
		}
	}
	if len(missing) == 0 {
		return
	}
	// 补帧上限 512（超出部分若已不在环内 → gap）
	if len(missing) > 512 {
		missing = missing[len(missing)-512:]
	}
	if firstSeq > 0 && missing[0].Seq > firstSeq {
		gap, _ := json.Marshal(map[string]any{"type": "cast_gap", "castId": castID,
			"from": lastSeq + 1, "to": missing[0].Seq - 1, "reason": "dropped"})
		ws.writeText(gap)
	}
	for _, f := range missing {
		b, _ := json.Marshal(map[string]any{"type": "cast_chunk", "ts": f.TS,
			"castId": castID, "seq": f.Seq, "ch": string(f.Ch), "text": f.Text})
		ws.writeText(b)
	}
}

// castsSection agent 快照 casts 层（L.3：castId/tag/PID/进度/quality/exitCode/droppedBytes；
// 紧凑口径 Top N + 总数，不内联原始字节流）。
func (s *Server) castsSection(maxItems int) map[string]any {
	if s.casts == nil {
		return map[string]any{"count": 0, "enabled": false}
	}
	list := s.casts.List()
	total := len(list)
	if total > maxItems {
		list = list[total-maxItems:] // 最近 N 条
	}
	running := 0
	for _, c := range list {
		if v, ok := c["state"].(string); ok && v == "running" {
			running++
		}
	}
	return map[string]any{"count": total, "enabled": true, "running": running, "items": list,
		"replayLink": "/api/v1/casts/<id>"}
}
