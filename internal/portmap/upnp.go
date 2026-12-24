package portmap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// UPnP IGD: SSDP discovery finds the router, its description says where
// its WAN connection service is, and SOAP calls on that service make the
// mapping and give the external address. Every address the router gives
// must point back at the router itself: a description or control address
// elsewhere is not followed.

// igdServices are the services that make mappings, the newest first.
var igdServices = []string{
	"urn:schemas-upnp-org:service:WANIPConnection:2",
	"urn:schemas-upnp-org:service:WANIPConnection:1",
	"urn:schemas-upnp-org:service:WANPPPConnection:1",
}

const (
	// maxRouters bounds the routers one discovery follows.
	maxRouters = 4
	// maxDepth bounds the device tree searched for a service.
	maxDepth = 8
	// upnpOnlyPermanent is the error a router gives that takes only
	// mappings without a lease (OnlyPermanentLeasesSupported).
	upnpOnlyPermanent = 725
	upnpDescription   = "Mnet"
	// upnpMoreWait is how long discovery listens on after the first router.
	upnpMoreWait = 250 * time.Millisecond
)

// upnpService is a WAN connection service on one router.
type upnpService struct {
	router  netip.Addr
	kind    string
	control string // absolute http URL on router
}

func (c *Client) mapUPnP(ctx context.Context, internal uint16, lifetime time.Duration) (*Mapping, error) {
	locations, err := c.discover(ctx)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, loc := range locations {
		svc, err := c.describe(ctx, loc)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		m, err := c.mapOn(ctx, svc, internal, lifetime)
		if err == nil {
			return m, nil
		}
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil, errors.New("UPnP: no router answered")
	}
	return nil, errors.Join(errs...)
}

// ssdpLocation is where one router that answered keeps its description.
type ssdpLocation struct {
	router netip.Addr
	url    *url.URL
}

func (c *Client) discover(ctx context.Context) ([]ssdpLocation, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.SetReadDeadline(time.Now()) })
	defer stop()
	to := c.ssdpAddr()
	var out []ssdpLocation
	for _, st := range []string{"urn:schemas-upnp-org:device:InternetGatewayDevice:1", "urn:schemas-upnp-org:device:InternetGatewayDevice:2"} {
		search := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: " + st + "\r\n\r\n"
		if _, err := conn.WriteToUDPAddrPort([]byte(search), to); err != nil {
			return nil, err
		}
	}
	conn.SetReadDeadline(time.Now().Add(upnpWait))
	buf := make([]byte, 2048)
	for len(out) < maxRouters {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			break
		}
		if loc, ok := parseSSDP(buf[:n], from.Addr().Unmap()); ok && !hasLocation(out, loc) {
			if len(out) == 0 {
				// A home has one router, and it answers at once; another
				// answering within a moment is still heard.
				conn.SetReadDeadline(time.Now().Add(upnpMoreWait))
			}
			out = append(out, loc)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out, nil
}

func hasLocation(list []ssdpLocation, loc ssdpLocation) bool {
	for _, l := range list {
		if l.url.String() == loc.url.String() {
			return true
		}
	}
	return false
}

// parseSSDP reads a discovery answer from router and returns its
// description's location, which must be a plain http address on the router
// itself, written as a literal address.
func parseSSDP(msg []byte, router netip.Addr) (ssdpLocation, bool) {
	r := bufio.NewReader(bytes.NewReader(msg))
	resp, err := http.ReadResponse(r, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		return ssdpLocation{}, false
	}
	resp.Body.Close()
	u, ok := onRouter(resp.Header.Get("Location"), router)
	if !ok {
		return ssdpLocation{}, false
	}
	return ssdpLocation{router: router, url: u}, true
}

// onRouter parses raw and keeps it only as an http URL whose host is
// router's own address.
func onRouter(raw string, router netip.Addr) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Opaque != "" {
		return nil, false
	}
	host, err := netip.ParseAddr(u.Hostname())
	if err != nil || host.Unmap() != router {
		return nil, false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n <= 0 || n > 65535 {
			return nil, false
		}
	}
	return u, true
}

// upnpDevice is the part of a device description this package reads.
type upnpDevice struct {
	Services []struct {
		Type    string `xml:"serviceType"`
		Control string `xml:"controlURL"`
	} `xml:"serviceList>service"`
	Devices []upnpDevice `xml:"deviceList>device"`
}

type upnpRoot struct {
	URLBase string     `xml:"URLBase"`
	Device  upnpDevice `xml:"device"`
}

func (c *Client) describe(ctx context.Context, loc ssdpLocation) (upnpService, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc.url.String(), nil)
	if err != nil {
		return upnpService{}, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return upnpService{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return upnpService{}, fmt.Errorf("UPnP: description: http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return upnpService{}, err
	}
	return parseDescription(body, loc)
}

// parseDescription finds the best WAN connection service in a description
// and resolves its control address, which must also be on the router.
func parseDescription(body []byte, loc ssdpLocation) (upnpService, error) {
	var root upnpRoot
	if err := xml.Unmarshal(body, &root); err != nil {
		return upnpService{}, fmt.Errorf("UPnP: description: %w", err)
	}
	base := loc.url
	if root.URLBase != "" {
		u, ok := onRouter(root.URLBase, loc.router)
		if !ok {
			return upnpService{}, errors.New("UPnP: the description's base address is not on the router")
		}
		base = u
	}
	for _, kind := range igdServices {
		if control, ok := findService(&root.Device, kind, 0); ok {
			ref, err := url.Parse(strings.TrimSpace(control))
			if err != nil {
				return upnpService{}, err
			}
			abs, ok := onRouter(base.ResolveReference(ref).String(), loc.router)
			if !ok {
				return upnpService{}, errors.New("UPnP: the control address is not on the router")
			}
			return upnpService{router: loc.router, kind: kind, control: abs.String()}, nil
		}
	}
	return upnpService{}, errors.New("UPnP: the router offers no WAN connection service")
}

func findService(d *upnpDevice, kind string, depth int) (string, bool) {
	if depth > maxDepth {
		return "", false
	}
	for _, s := range d.Services {
		if strings.TrimSpace(s.Type) == kind && s.Control != "" {
			return s.Control, true
		}
	}
	for i := range d.Devices {
		if control, ok := findService(&d.Devices[i], kind, depth+1); ok {
			return control, true
		}
	}
	return "", false
}

// upnpError is a router's refusal of a SOAP call.
type upnpError struct{ code int }

func (e upnpError) Error() string { return fmt.Sprintf("UPnP: the router refused (error %d)", e.code) }

// soap calls action on the service with args (name, value pairs) and
// returns the answer's out arguments by name.
func (c *Client) soap(ctx context.Context, svc upnpService, action string, args ...string) (map[string]string, error) {
	var body strings.Builder
	body.WriteString(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:`)
	body.WriteString(action + ` xmlns:u="` + svc.kind + `">`)
	for i := 0; i+1 < len(args); i += 2 {
		body.WriteString("<" + args[i] + ">")
		xml.EscapeText(&body, []byte(args[i+1]))
		body.WriteString("</" + args[i] + ">")
	}
	body.WriteString(`</u:` + action + `></s:Body></s:Envelope>`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, svc.control, strings.NewReader(body.String()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+svc.kind+"#"+action+`"`)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	values := soapValues(raw)
	if resp.StatusCode != http.StatusOK {
		code, _ := strconv.Atoi(values["errorCode"])
		return nil, upnpError{code: code}
	}
	return values, nil
}

// soapValues is every element of a SOAP answer that holds only text, by
// its local name. An answer is small and flat, so this is all it needs.
func soapValues(raw []byte) map[string]string {
	out := map[string]string{}
	d := xml.NewDecoder(bytes.NewReader(raw))
	var name string
	var text strings.Builder
	for len(out) < 64 {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name = t.Name.Local
			text.Reset()
		case xml.CharData:
			if text.Len() < 256 {
				text.Write(t)
			}
		case xml.EndElement:
			if name == t.Name.Local {
				out[name] = strings.TrimSpace(text.String())
			}
			name = ""
		}
	}
	return out
}

func (c *Client) mapOn(ctx context.Context, svc upnpService, internal uint16, lifetime time.Duration) (*Mapping, error) {
	u, _ := url.Parse(svc.control)
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		port = 80
	}
	local, err := localAddrTo(netip.AddrPortFrom(svc.router, uint16(port)))
	if err != nil {
		return nil, err
	}
	got, err := c.soap(ctx, svc, "GetExternalIPAddress")
	if err != nil {
		return nil, err
	}
	external, err := netip.ParseAddr(got["NewExternalIPAddress"])
	if err != nil || !external.Unmap().Is4() {
		return nil, errors.New("UPnP: the router gave no external address")
	}
	ext := strconv.Itoa(int(internal))
	add := func(lease time.Duration) error {
		_, err := c.soap(ctx, svc, "AddPortMapping",
			"NewRemoteHost", "", "NewExternalPort", ext, "NewProtocol", "UDP",
			"NewInternalPort", ext, "NewInternalClient", local.String(), "NewEnabled", "1",
			"NewPortMappingDescription", upnpDescription, "NewLeaseDuration", strconv.Itoa(int(lease/time.Second)))
		return err
	}
	granted := lifetime
	err = add(lifetime)
	var refused upnpError
	if errors.As(err, &refused) && refused.code == upnpOnlyPermanent {
		// Kept until released or the router restarts; renewed all the same.
		granted, err = lifetime, add(0)
	}
	if err != nil {
		return nil, err
	}
	return &Mapping{
		External: netip.AddrPortFrom(external.Unmap(), internal), Internal: internal, Method: "upnp", Lifetime: granted,
		renew: func(ctx context.Context, lifetime time.Duration) (*Mapping, error) {
			return c.mapOn(ctx, svc, internal, lifetime)
		},
		release: func(ctx context.Context) error {
			_, err := c.soap(ctx, svc, "DeletePortMapping", "NewRemoteHost", "", "NewExternalPort", ext, "NewProtocol", "UDP")
			return err
		},
	}, nil
}
