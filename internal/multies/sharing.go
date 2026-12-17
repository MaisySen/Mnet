package multies

// What a device shares, and the one service route a device's own requests go
// through (service/device). Multies writes sharing in camelCase like its
// other answers. The device view is written with the names the apps read;
// camelCase is read as well, so that the two sides cannot differ over it.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/netmap"
)

// maxAlways bounds the Always allow entries of one device's copy.
const maxAlways = 50

// Always is one entry of a device's copy of its Always allow list. The
// device itself holds the real one; this one is for display only.
type Always struct {
	Kind  string
	ID    string
	Level access.Level
	Until int64 // Unix milliseconds, 0 for no end
}

// Sharing is one device's permissions as Multies sends them.
type Sharing struct {
	DeviceName string
	netmap.Sharing
	Always []Always
	Paused bool
}

// ParseSharing reads a sharing object. Every field must be there and well
// formed; otherwise all of it is refused, and the caller keeps what it has.
func ParseSharing(raw []byte) (*Sharing, bool) {
	var in struct {
		Rev           int64           `json:"rev" mnet:"required"`
		DeviceName    string          `json:"deviceName" mnet:"required"`
		Grants        *[]access.Grant `json:"grants" mnet:"required"`
		AlwaysAllowed bool            `json:"alwaysAllowed" mnet:"required"`
		AlwaysStop    int64           `json:"alwaysStop" mnet:"required"`
		Always        *[]struct {
			Kind  string `json:"kind" mnet:"required"`
			ID    string `json:"id" mnet:"required"`
			Level string `json:"level" mnet:"required"`
			Until *int64 `json:"until" mnet:"required"`
		} `json:"always" mnet:"required"`
		Paused bool `json:"paused" mnet:"required"`
	}
	if DecodeAnswer(raw, &in) != nil || in.Grants == nil || in.Always == nil {
		return nil, false
	}
	name := CleanLabel(in.DeviceName, MaxDeviceName)
	if in.Rev < 1 || in.AlwaysStop < 0 || name == "" || !access.ValidGrants(*in.Grants) || len(*in.Always) > maxAlways {
		return nil, false
	}
	out := &Sharing{DeviceName: name, Paused: in.Paused,
		Sharing: netmap.Sharing{Rev: in.Rev, Grants: append([]access.Grant{}, *in.Grants...), AlwaysAllowed: in.AlwaysAllowed, AlwaysStop: in.AlwaysStop}}
	for _, a := range *in.Always {
		level := access.Parse(a.Level)
		if (a.Kind != access.KindDevice && a.Kind != access.KindPerson) || !access.ValidID(a.ID) || level < access.View || a.Until != nil && *a.Until <= 0 {
			return nil, false
		}
		entry := Always{Kind: a.Kind, ID: a.ID, Level: level}
		if a.Until != nil {
			entry.Until = *a.Until
		}
		out.Always = append(out.Always, entry)
	}
	return out, true
}

// Device sends one request of a device to Multies and returns the device
// view it answers. body is the request with its enrollmentId, which the
// caller sets from the device's credential, never from the device's words.
func (c *Client) Device(ctx context.Context, body any) (*netmap.DeviceView, error) {
	data, err := c.fetch(ctx, "device", "/api/mnet/service/device", body, maxDeviceBody)
	if err != nil {
		return nil, err
	}
	view, ok := parseDeviceView(data)
	if !ok {
		return nil, &Unreachable{Op: "device", Reason: "answer not in the agreed shape"}
	}
	return view, nil
}

func parseDeviceView(data []byte) (*netmap.DeviceView, bool) {
	view := &netmap.DeviceView{}
	if DecodeAnswer(data, view) != nil {
		renamed, ok := snakeKeys(data)
		view = &netmap.DeviceView{}
		if !ok || DecodeAnswer(renamed, view) != nil {
			return nil, false
		}
	}
	view.Tidy()
	clean := func(s *string) { *s = CleanLabel(*s, maxLabel) }
	clean(&view.Device.Name)
	for i := range view.Grants {
		clean(&view.Grants[i].Name)
	}
	for i := range view.People {
		clean(&view.People[i].Name)
	}
	for i := range view.Devices {
		clean(&view.Devices[i].Name)
		view.Devices[i].PubKey = "" // the control server's to say
	}
	record := func(r *netmap.SessionRecord) { clean(&r.Viewer); clean(&r.ViewerDevice) }
	if view.History != nil {
		for i := range *view.History {
			record(&(*view.History)[i])
		}
	}
	if view.Notices != nil {
		for i := range *view.Notices {
			n := &(*view.Notices)[i]
			clean(&n.Device)
			clean(&n.Name)
			if n.Session != nil {
				record(n.Session)
			}
		}
	}
	return view, true
}

// snakeKeys rewrites object keys from camelCase to snake_case and leaves
// everything else, duplicates included, for DecodeAnswer to judge.
func snakeKeys(raw []byte) ([]byte, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var w bytes.Buffer
	if !snakeValue(d, 0, &w) {
		return nil, false
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false
	}
	return w.Bytes(), true
}

func snakeValue(d *json.Decoder, depth int, w *bytes.Buffer) bool {
	token, err := d.Token()
	if err != nil || depth > maxAnswerDepth {
		return false
	}
	open, isDelim := token.(json.Delim)
	if !isDelim {
		b, err := json.Marshal(token)
		w.Write(b)
		return err == nil
	}
	w.WriteString(open.String())
	for first := true; d.More(); first = false {
		if !first {
			w.WriteByte(',')
		}
		if open == '{' {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok {
				return false
			}
			b, _ := json.Marshal(snakeName(name))
			w.Write(b)
			w.WriteByte(':')
		}
		if !snakeValue(d, depth+1, w) {
			return false
		}
	}
	end, err := d.Token()
	if err != nil {
		return false
	}
	w.WriteString(end.(json.Delim).String())
	return true
}

func snakeName(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b = append(b, '_', c+32)
		} else {
			b = append(b, c)
		}
	}
	return string(b)
}
