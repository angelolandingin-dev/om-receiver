package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

type XMPPCredentials struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type XMPPReactionEvent struct {
	FromJID   string
	ChatKey   string
	MessageID string
	Emoji     string
	IsRoom    bool
}

type XMPPPresenceEvent struct {
	FromJID    string
	Status     string
	StatusText string
}

type XMPPTypingEvent struct {
	FromJID string
	IsRoom  bool
	Typing  bool
}

type XMPPReceiptEvent struct {
	MessageID       string
	Delivered       bool
	ServerDelivered bool
	Displayed       bool
}

type XMPPCallbacks struct {
	OnRoster       func(contacts []Contact)
	OnMessage      func(msg Message)
	OnReaction     func(ev XMPPReactionEvent)
	OnPresence     func(ev XMPPPresenceEvent)
	OnTyping       func(ev XMPPTypingEvent)
	OnReceipt      func(ev XMPPReceiptEvent)
	OnDisconnected func(err error)
}

type XMPPClient struct {
	conn    net.Conn
	writeMu sync.Mutex
	stopCh  chan struct{}
	closed  bool
	closeMu sync.Mutex

	host     string
	port     int
	username string
	myJID    string
	selfName string
	cb       XMPPCallbacks
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func generateMessageID() string {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	buf := make([]byte, 6)
	_, _ = rand.Read(buf)
	for i := range buf {
		buf[i] = chars[int(buf[i])%len(chars)]
	}
	return string(buf) + time.Now().Format("20060102150405")
}

func bareJID(jid string) string {
	if idx := strings.IndexByte(jid, '/'); idx != -1 {
		return jid[:idx]
	}
	return jid
}

func jidLocalPart(jid string) string {
	b := bareJID(jid)
	if idx := strings.IndexByte(b, '@'); idx != -1 {
		return b[:idx]
	}
	return b
}

func (c *XMPPClient) sendRaw(s string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.conn == nil {
		return errors.New("not connected")
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := io.WriteString(c.conn, s)
	_ = c.conn.SetWriteDeadline(time.Time{})
	return err
}

func DialAndLoginXMPP(creds XMPPCredentials, cb XMPPCallbacks) (*XMPPClient, error) {
	host := strings.TrimSpace(creds.Host)
	if host == "" {
		return nil, errors.New("server host is required")
	}
	port := creds.Port
	if port <= 0 {
		port = 14121
	}
	user := strings.TrimSpace(creds.Username)
	if user == "" || creds.Password == "" {
		return nil, errors.New("username and password are required")
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to %s: %w", addr, err)
	}

	c := &XMPPClient{
		conn:     conn,
		stopCh:   make(chan struct{}),
		host:     host,
		port:     port,
		username: user,
		selfName: user,
		cb:       cb,
	}

	if err := c.handshake(user, creds.Password); err != nil {
		_ = conn.Close()
		return nil, err
	}

	go c.keepaliveLoop()
	go c.readLoop()

	return c, nil
}

func (c *XMPPClient) openStream() error {
	hdr := fmt.Sprintf(
		`<stream:stream to='%s' xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' version='1.0'>`,
		xmlEscape(c.host),
	)
	return c.sendRaw(hdr)
}

func (c *XMPPClient) handshake(user, password string) error {
	_ = c.conn.SetDeadline(time.Now().Add(15 * time.Second))
	defer func() { _ = c.conn.SetDeadline(time.Time{}) }()

	if err := c.openStream(); err != nil {
		return fmt.Errorf("stream open failed: %w", err)
	}

	dec := xml.NewDecoder(bufio.NewReader(c.conn))
	if err := waitForElement(dec, "features"); err != nil {
		return fmt.Errorf("server greeting failed: %w", err)
	}

	// SASL PLAIN with Output Messenger client attributes (from OM.Client.SaslHandler)
	plain := base64.StdEncoding.EncodeToString([]byte("\x00" + user + "\x00" + password))
	authStanza := fmt.Sprintf(
		`<auth xmlns='urn:ietf:params:xml:ns:xmpp-sasl' mechanism='PLAIN' os='win^3.0.16.0' notwowayauth='1'>%s</auth>`,
		plain,
	)
	if err := c.sendRaw(authStanza); err != nil {
		return fmt.Errorf("failed to send credentials: %w", err)
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("authentication response error: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "success" {
			_ = dec.Skip()
			break
		}
		if se.Name.Local == "failure" {
			detail := parseAuthFailure(dec, se)
			return errors.New(detail)
		}
	}

	// Reopen stream after SASL success
	if err := c.openStream(); err != nil {
		return fmt.Errorf("post-auth stream reopen failed: %w", err)
	}
	dec = xml.NewDecoder(bufio.NewReader(c.conn))
	if err := waitForElement(dec, "features"); err != nil {
		return fmt.Errorf("post-auth features failed: %w", err)
	}

	// Resource bind
	bindIQ := `<iq type='set' id='bind_1'><bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'><resource>om-receiver</resource></bind></iq>`
	if err := c.sendRaw(bindIQ); err != nil {
		return fmt.Errorf("bind send failed: %w", err)
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("bind response failed: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "iq" {
			var iq rawIQ
			if err := dec.DecodeElement(&iq, &se); err != nil {
				return fmt.Errorf("bind decode failed: %w", err)
			}
			if iq.Type == "error" {
				return errors.New("server rejected resource bind (account may be active elsewhere)")
			}
			if iq.Bind != nil && iq.Bind.JID != "" {
				c.myJID = iq.Bind.JID
			}
			break
		}
	}
	if c.myJID == "" {
		c.myJID = user + "@a/om-receiver"
	}

	// Session IQ
	_ = c.sendRaw(`<iq type='set' id='sess_1'><session xmlns='urn:ietf:params:xml:ns:xmpp-session'/></iq>`)
	// Roster IQ (OM.Client.XMPPClient.RequestRoster)
	_ = c.sendRaw(`<iq type='get' id='roster_1'><query xmlns='jabber:iq:roster' minify='1' syncpersonalmessage='1' nofiledownload='1' userscount='0'/></iq>`)
	// Initial presence
	_ = c.sendRaw(`<presence><priority>0</priority></presence>`)

	return nil
}

func waitForElement(dec *xml.Decoder, localName string) error {
	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == localName {
			return dec.Skip()
		}
	}
}

func parseAuthFailure(dec *xml.Decoder, se xml.StartElement) string {
	detail := ""
	for _, a := range se.Attr {
		if strings.EqualFold(a.Name.Local, "Detail") && a.Value != "" {
			detail = a.Value
		}
	}
	var inner struct {
		InnerXML string `xml:",innerxml"`
	}
	_ = dec.DecodeElement(&inner, &se)
	if strings.Contains(inner.InnerXML, "Required Two Way Authentication") {
		return "Server requires Two-Way Authentication (not yet supported)"
	}
	if detail != "" {
		return "Authentication failed: " + detail
	}
	if strings.Contains(inner.InnerXML, "not-authorized") {
		return "Invalid username or password"
	}
	return "Authentication failed"
}

func (c *XMPPClient) keepaliveLoop() {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			if err := c.sendRaw(" "); err != nil {
				c.handleDisconnect(err)
				return
			}
		}
	}
}

type rawIQ struct {
	Type  string   `xml:"type,attr"`
	ID    string   `xml:"id,attr"`
	From  string   `xml:"from,attr"`
	Bind  *rawBind `xml:"bind"`
	Query *rawQuery `xml:"query"`
	Ping  *struct{} `xml:"ping"`
}

type rawBind struct {
	JID string `xml:"jid"`
}

type rawQuery struct {
	XMLName xml.Name        `xml:"query"`
	Items   []rawRosterItem `xml:"item"`
}

type rawRosterItem struct {
	JID             string `xml:"jid,attr"`
	Name            string `xml:"name,attr"`
	Email           string `xml:"email,attr"`
	Status          string `xml:"status,attr"`
	PersonalMessage string `xml:"personalmessage,attr"`
	Group           string `xml:"group"`
}

type rawMessage struct {
	ID             string       `xml:"id,attr"`
	From           string       `xml:"from,attr"`
	To             string       `xml:"to,attr"`
	Type           string       `xml:"type,attr"`
	Chatroom       string       `xml:"chatroom,attr"`
	Buzz           string       `xml:"buzz,attr"`
	ReplyMessageID string       `xml:"reply_message_id,attr"`
	MTable         string       `xml:"mtable,attr"`
	RM             string       `xml:"rm,attr"`
	Priority       string       `xml:"priority,attr"`
	Body           string       `xml:"body"`
	Subject        string       `xml:"subject"`
	XEvent         *rawXEvent   `xml:"x"`
	Composing      *struct{}    `xml:"composing"`
	Paused         *struct{}    `xml:"paused"`
	Active         *struct{}    `xml:"active"`
}

type rawXEvent struct {
	ID              string    `xml:"id"`
	Reacted         *struct{} `xml:"reacted"`
	Delivered       *struct{} `xml:"delivered"`
	ServerDelivered *struct{} `xml:"serverdelivered"`
	Displayed       *struct{} `xml:"displayed"`
	Acknowledged    *struct{} `xml:"acknowledged"`
	Composing       *struct{} `xml:"composing"`
}

type rawPresence struct {
	From   string `xml:"from,attr"`
	Type   string `xml:"type,attr"`
	Show   string `xml:"show"`
	Status string `xml:"status"`
}

func (c *XMPPClient) readLoop() {
	dec := xml.NewDecoder(bufio.NewReader(c.conn))
	for {
		tok, err := dec.Token()
		if err != nil {
			c.handleDisconnect(err)
			return
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "iq":
			var iq rawIQ
			if err := dec.DecodeElement(&iq, &se); err == nil {
				c.handleIQ(iq)
			}
		case "message":
			var m rawMessage
			if err := dec.DecodeElement(&m, &se); err == nil {
				c.handleMessage(m)
			}
		case "presence":
			var p rawPresence
			if err := dec.DecodeElement(&p, &se); err == nil {
				c.handlePresence(p)
			}
		default:
			_ = dec.Skip()
		}
	}
}

func (c *XMPPClient) handleIQ(iq rawIQ) {
	if iq.Type == "get" && iq.ID != "" {
		// Reply cleanly to server pings/disco queries so session stays alive
		toAttr := ""
		if iq.From != "" {
			toAttr = fmt.Sprintf(" to='%s'", xmlEscape(iq.From))
		}
		_ = c.sendRaw(fmt.Sprintf(`<iq type='result' id='%s'%s/>`, xmlEscape(iq.ID), toAttr))
		return
	}
	if iq.Query != nil && len(iq.Query.Items) > 0 && c.cb.OnRoster != nil {
		contacts := make([]Contact, 0, len(iq.Query.Items))
		for _, it := range iq.Query.Items {
			jid := strings.TrimSpace(it.JID)
			if jid == "" {
				continue
			}
			srvID, _ := strconv.ParseInt(jidLocalPart(jid), 10, 64)
			name := strings.TrimSpace(it.Name)
			if name == "" {
				name = jidLocalPart(jid)
			}
			contacts = append(contacts, Contact{
				UserID:          srvID,
				ServerUserID:    srvID,
				UserKey:         bareJID(jid),
				DisplayName:     name,
				GroupName:       strings.TrimSpace(it.Group),
				Email:           strings.TrimSpace(it.Email),
				PersonalMessage: strings.TrimSpace(it.PersonalMessage),
				Status:          strings.TrimSpace(it.Status),
				IsActive:        true,
			})
		}
		if len(contacts) > 0 {
			c.cb.OnRoster(contacts)
		}
	}
}

func (c *XMPPClient) handlePresence(p rawPresence) {
	if p.From == "" || c.cb.OnPresence == nil {
		return
	}
	status := "Online"
	switch strings.ToLower(strings.TrimSpace(p.Type)) {
	case "unavailable":
		status = "Offline"
	case "invisible":
		status = "Invisible"
	default:
		switch strings.ToLower(strings.TrimSpace(p.Show)) {
		case "away":
			status = "Away"
		case "xa":
			status = "Idle"
		case "dnd":
			status = "Busy"
		case "lunch":
			status = "Lunch"
		case "meet":
			status = "Meeting"
		case "mobile":
			status = "Mobile"
		}
	}
	c.cb.OnPresence(XMPPPresenceEvent{
		FromJID:    bareJID(p.From),
		Status:     status,
		StatusText: strings.TrimSpace(p.Status),
	})
}

func (c *XMPPClient) handleMessage(rm rawMessage) {
	bareFrom := bareJID(strings.TrimSpace(rm.From))
	// Ignore server-internal sync/control stanzas (no user/room JID or non-chat type like headline/normal/error)
	if bareFrom == "" || !strings.Contains(bareFrom, "@") {
		return
	}
	if rm.Type != "" && rm.Type != "chat" && rm.Type != "groupchat" {
		return
	}

	isRoom := rm.Type == "groupchat" || rm.Chatroom == "1" || strings.Contains(rm.From, "@conference.")

	// Handle x:event stanzas (reactions, receipts, typing)
	if rm.XEvent != nil {
		if rm.XEvent.Reacted != nil && rm.XEvent.ID != "" {
			if c.cb.OnReaction != nil {
				c.cb.OnReaction(XMPPReactionEvent{
					FromJID:   rm.From,
					ChatKey:   bareFrom,
					MessageID: rm.XEvent.ID,
					Emoji:     rm.RM,
					IsRoom:    isRoom,
				})
			}
			if rm.Body == "" {
				return
			}
		}
		if (rm.XEvent.Delivered != nil || rm.XEvent.ServerDelivered != nil || rm.XEvent.Displayed != nil) && rm.XEvent.ID != "" {
			if c.cb.OnReceipt != nil {
				c.cb.OnReceipt(XMPPReceiptEvent{
					MessageID:       rm.XEvent.ID,
					Delivered:       rm.XEvent.Delivered != nil,
					ServerDelivered: rm.XEvent.ServerDelivered != nil,
					Displayed:       rm.XEvent.Displayed != nil,
				})
			}
			if rm.Body == "" {
				return
			}
		}
		if rm.XEvent.Composing != nil && rm.Body == "" {
			if c.cb.OnTyping != nil {
				c.cb.OnTyping(XMPPTypingEvent{FromJID: bareFrom, IsRoom: isRoom, Typing: true})
			}
			return
		}
	}

	if rm.Composing != nil && rm.Body == "" {
		if c.cb.OnTyping != nil {
			c.cb.OnTyping(XMPPTypingEvent{FromJID: bareFrom, IsRoom: isRoom, Typing: true})
		}
		return
	}
	if (rm.Paused != nil || rm.Active != nil) && rm.Body == "" {
		if c.cb.OnTyping != nil {
			c.cb.OnTyping(XMPPTypingEvent{FromJID: bareFrom, IsRoom: isRoom, Typing: false})
		}
		return
	}

	body := rm.Body
	if body == "" && rm.Buzz != "1" {
		return
	}
	if rm.Buzz == "1" && body == "" {
		body = "BUZZ!"
	}

	now := time.Now()
	msgID := rm.ID
	if msgID == "" {
		msgID = generateMessageID()
	}

	// For MUC groupchat, sender resource is after '/'
	senderName := jidLocalPart(rm.From)
	if isRoom {
		if idx := strings.IndexByte(rm.From, '/'); idx != -1 && idx+1 < len(rm.From) {
			senderName = rm.From[idx+1:]
		}
	}

	srvID, _ := strconv.ParseInt(jidLocalPart(rm.From), 10, 64)
	msg := Message{
		Table:          "M" + now.Format("200601"),
		LogID:          now.UnixNano(),
		Date:           now.Format("2006-01-02"),
		Time:           now.Format("15:04:05"),
		UserID:         srvID,
		Type:           "R",
		From:           senderName,
		To:             c.selfName,
		ChatKey:        bareFrom,
		GroupChatKey:   "",
		IsChatroom:     isRoom,
		IsOutgoing:     strings.EqualFold(bareFrom, bareJID(c.myJID)),
		MessageID:      msgID,
		ReplyMessageID: rm.ReplyMessageID,
		Message:        body,
		Subject:        rm.Subject,
		Priority:       rm.Priority,
		IsBuzz:         rm.Buzz == "1" || strings.EqualFold(strings.TrimSpace(body), "BUZZ!"),
	}
	if isRoom {
		msg.GroupChatKey = bareFrom
		msg.ConvoKey = "room:" + bareFrom
	}

	// Send delivery receipt back for incoming DMs
	if !msg.IsOutgoing && !isRoom && msgID != "" {
		_ = c.sendRaw(fmt.Sprintf(
			`<message to='%s' from='%s' type='chat'><x xmlns='jabber:x:event'><delivered/><id>%s</id></x></message>`,
			xmlEscape(bareFrom), xmlEscape(c.myJID), xmlEscape(msgID),
		))
	}

	if c.cb.OnMessage != nil {
		c.cb.OnMessage(msg)
	}
}

func (c *XMPPClient) SendChat(toJID, body, replyMsgID string, isRoom bool) (string, error) {
	msgID := generateMessageID()
	msgType := "chat"
	extra := ""
	if isRoom {
		msgType = "groupchat"
		extra += ` chatroom='1'`
	}
	if replyMsgID != "" {
		extra += fmt.Sprintf(` reply_message_id='%s'`, xmlEscape(replyMsgID))
	}
	stanza := fmt.Sprintf(
		`<message id='%s' to='%s' from='%s' type='%s'%s><body>%s</body><x xmlns='jabber:x:event'><delivered/><displayed/></x></message>`,
		xmlEscape(msgID), xmlEscape(toJID), xmlEscape(c.myJID), msgType, extra, xmlEscape(body),
	)
	return msgID, c.sendRaw(stanza)
}

func (c *XMPPClient) SendBuzz(toJID string) (string, error) {
	msgID := generateMessageID()
	stanza := fmt.Sprintf(
		`<message id='%s' to='%s' from='%s' type='chat' buzz='1'><body>BUZZ!</body></message>`,
		xmlEscape(msgID), xmlEscape(toJID), xmlEscape(c.myJID),
	)
	return msgID, c.sendRaw(stanza)
}

func (c *XMPPClient) SendReaction(toJID, origMsgID, emoji, tableName string, isRoom bool) error {
	if tableName == "" {
		tableName = "M" + time.Now().Format("200601")
	}
	msgType := "chat"
	extra := ""
	target := toJID
	if isRoom {
		msgType = "groupchat"
		extra = ` chatroom='1'`
		if !strings.Contains(target, "/") && c.selfName != "" {
			target = target + "/" + c.selfName
		}
	}
	dt := time.Now().UTC().Format("2006-01-02 15:04:05")
	stanza := fmt.Sprintf(
		`<message to='%s' from='%s' type='%s'%s mtable='%s' dt='%s' rm='%s'><x xmlns='jabber:x:event'><reacted/><id>%s</id></x></message>`,
		xmlEscape(target), xmlEscape(c.myJID), msgType, extra,
		xmlEscape(tableName), xmlEscape(dt), xmlEscape(emoji), xmlEscape(origMsgID),
	)
	return c.sendRaw(stanza)
}

func (c *XMPPClient) SendAck(toJID, origMsgID, tableName string, isRoom bool) error {
	msgType := "chat"
	extra := ""
	if isRoom {
		msgType = "groupchat"
		extra = ` chatroom='1'`
	}
	stanza := fmt.Sprintf(
		`<message to='%s' from='%s' type='%s'%s mtable='%s'><x xmlns='jabber:x:event'><acknowledged/><id>%s</id></x></message>`,
		xmlEscape(toJID), xmlEscape(c.myJID), msgType, extra, xmlEscape(tableName), xmlEscape(origMsgID),
	)
	return c.sendRaw(stanza)
}

func (c *XMPPClient) SendReadReceipt(toJID, origMsgID string, isRoom bool) error {
	if toJID == "" || origMsgID == "" {
		return nil
	}
	msgType := "chat"
	extra := ""
	if isRoom {
		msgType = "groupchat"
		extra = ` chatroom='1'`
	}
	dt := time.Now().UTC().Format("2006-01-02 15:04:05")
	stanza := fmt.Sprintf(
		`<message to='%s' from='%s' type='%s'%s dt='%s'><x xmlns='jabber:x:event'><displayed/><id>%s</id></x></message>`,
		xmlEscape(toJID), xmlEscape(c.myJID), msgType, extra, xmlEscape(dt), xmlEscape(origMsgID),
	)
	return c.sendRaw(stanza)
}

func (c *XMPPClient) SendPresence(presenceType, show, statusText string) error {
	var b strings.Builder
	if presenceType != "" {
		fmt.Fprintf(&b, "<presence type='%s'>", xmlEscape(presenceType))
	} else {
		b.WriteString("<presence>")
	}
	if show != "" {
		fmt.Fprintf(&b, "<show>%s</show>", xmlEscape(show))
	}
	if statusText != "" {
		fmt.Fprintf(&b, "<status>%s</status>", xmlEscape(statusText))
	}
	b.WriteString("<priority>0</priority></presence>")
	return c.sendRaw(b.String())
}

func (c *XMPPClient) handleDisconnect(err error) {
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return
	}
	c.closed = true
	close(c.stopCh)
	if c.conn != nil {
		_ = c.conn.Close()
	}
	c.closeMu.Unlock()
	if c.cb.OnDisconnected != nil {
		c.cb.OnDisconnected(err)
	}
}

func (c *XMPPClient) Close() {
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return
	}
	c.closed = true
	close(c.stopCh)
	c.closeMu.Unlock()

	_ = c.sendRaw("</stream:stream>")
	if c.conn != nil {
		_ = c.conn.Close()
	}
}
