package access

import "testing"

func TestSessionBinding(t *testing.T) {
	svc := &Service{}
	svc.db = &Database{MainPassword: "owner", Passwords: map[string]*Entry{
		"active": {}, "blocked": {IsDeactivated: true}, "expired": {ExpiresAt: 1},
	}}
	for _, tc := range []struct{ packet, command, denial string }{
		{"AUTH:id|active", "GETCONF", "DENIED:device_mismatch"},
		{"GETCONF_RAW:id|active", "GETCONF_RAW", ""},
		{"AUTH:id|active", "GETCONF", ""},
		{"GETCONF:9000|other|active", "GETCONF", "DENIED:device_mismatch"},
		{"GETCONF:9000|id|blocked", "GETCONF", "DENIED:deactivated"},
		{"GETCONF_RAW:id|expired", "GETCONF_RAW", "DENIED:expired"},
		{"GETCONF:9000|id|missing", "GETCONF", "DENIED:wrong_password"},
		{"AUTH:other|owner", "GETCONF_RAW", ""},
	} {
		h, ok := parseHello(tc.packet, tc.command)
		if !ok || h.authorizeLocked(svc) != tc.denial {
			t.Errorf("unexpected result for %q", tc.packet)
		}
	}
	for _, packet := range []string{"AUTH:", "GETCONF:", "GETCONF_RAW:id|active", "GETCONF:9000||active"} {
		if _, ok := parseHello(packet, "GETCONF"); ok {
			t.Errorf("accepted %q", packet)
		}
	}
}

func TestWouldBindDeviceMatchesCanConnectAndBind(t *testing.T) {
	cases := []Entry{
		{MaxDevices: 1},
		{MaxDevices: 1, DeviceIDs: []string{"a"}},
		{MaxDevices: 2, DeviceIDs: []string{"a"}},
		{MaxDevices: 2, DeviceIDs: []string{"a", "b"}},
		{MaxDevices: 1, DeviceID: "a"},
		{MaxDevices: 2, DeviceID: "a"},
		{MaxDevices: 0, DeviceID: "x"},
	}
	for i, c := range cases {
		for _, dev := range []string{"a", "b", "c"} {
			ro := c
			ro.DeviceIDs = append([]string(nil), c.DeviceIDs...)
			rw := c
			rw.DeviceIDs = append([]string(nil), c.DeviceIDs...)
			if got, want := ro.wouldBindDevice(dev), rw.canConnectAndBind(dev); got != want {
				t.Fatalf("case %d dev %s: wouldBind=%v canConnectAndBind=%v", i, dev, got, want)
			}
			if len(ro.DeviceIDs) != len(c.DeviceIDs) || ro.DeviceID != c.DeviceID {
				t.Fatalf("case %d: wouldBindDevice must not modify the entry", i)
			}
		}
	}
}
