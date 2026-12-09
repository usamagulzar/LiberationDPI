package probe

import (
	"encoding/binary"
	"testing"
)

func TestBuildAndParse(t *testing.T) {
	q, err := BuildQuery("x.com")
	if err != nil {
		t.Fatal(err)
	}
	// question: 12-byte header + \x01x\x03com\x00 + type/class
	if len(q) != 12+7+4 || q[12] != 1 || q[14] != 3 {
		t.Fatalf("bad query % x", q)
	}
	// Build a response: header + same question + two answers (CNAME, A), using a compression pointer.
	resp := append([]byte{}, q...)
	resp[2], resp[3] = 0x81, 0x80
	binary.BigEndian.PutUint16(resp[6:], 2)
	resp = append(resp, 0xC0, 0x0C, 0, 5, 0, 1, 0, 0, 0, 60, 0, 2, 0xC0, 0x0C) // CNAME → pointer
	resp = append(resp, 0xC0, 0x0C, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 104, 244, 42, 1)
	ips, err := ParseA(resp)
	if err != nil || len(ips) != 1 || ips[0] != "104.244.42.1" {
		t.Fatalf("ips=%v err=%v", ips, err)
	}
	// NXDOMAIN
	resp[3] = 0x83
	if _, err := ParseA(resp); err == nil {
		t.Fatal("rcode must error")
	}
	// truncated must not panic
	for i := 0; i < len(resp); i++ {
		ParseA(resp[:i])
	}
	if _, err := BuildQuery("bad..host"); err == nil {
		t.Fatal("empty label must error")
	}
}
