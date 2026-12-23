package verhboat

import (
	"encoding/hex"
	"errors"
	"net"
	"testing"
	"time"

	"go.viam.com/test"
)

// stickAckPacket is an acknowledgement captured from a real STICK-DE3.
func stickAckPacket() []byte {
	packet, err := hex.DecodeString("537469636b5f33412500ffffffffffffffff000003000000ffffffffff000000ffffffffffffffff")
	if err != nil {
		panic(err)
	}
	return packet
}

func TestIsStickAck(t *testing.T) {
	test.That(t, isStickAck(stickAckPacket()), test.ShouldBeTrue)
	test.That(t, isStickAck(BuildStickQuickTrigger(StickQuickTrigger{Scene: 3, Command: StickColorSet})), test.ShouldBeFalse)
	test.That(t, isStickAck([]byte("Stick_3A")), test.ShouldBeFalse)
	test.That(t, isStickAck(nil), test.ShouldBeFalse)
}

func TestBroadcastAddr(t *testing.T) {
	for cidr, want := range map[string]string{
		"10.1.100.149/24":  "10.1.100.255",
		"172.16.5.9/16":    "172.16.255.255",
		"192.168.1.130/25": "192.168.1.255",
		"100.91.130.17/32": "<nil>",
		"fe80::1/64":       "<nil>",
	} {
		ip, n, err := net.ParseCIDR(cidr)
		test.That(t, err, test.ShouldBeNil)
		n.IP = ip
		test.That(t, broadcastAddr(n).String(), test.ShouldEqual, want)
	}
}

// fakeStick listens on another loopback address and acknowledges commands to
// the sender's port, ignoring the first `drop` packets.
func fakeStick(t *testing.T, drop int) (ip net.IP, port int, received chan []byte) {
	t.Helper()
	ip = net.IPv4(127, 0, 0, 2)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Skipf("cannot listen on %s: %v", ip, err)
	}
	t.Cleanup(func() { conn.Close() })

	received = make(chan []byte, 10)
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			received <- append([]byte(nil), buf[:n]...)
			if drop > 0 {
				drop--
				continue
			}
			conn.WriteToUDP(stickAckPacket(), from)
		}
	}()
	return ip, conn.LocalAddr().(*net.UDPAddr).Port, received
}

func TestSendBroadcastAck(t *testing.T) {
	packet := BuildStickQuickTrigger(StickQuickTrigger{Scene: 3, Command: StickColorSet, Red: 0xff})

	for name, tc := range map[string]struct {
		drop     int
		wantAck  bool
		wantErr  bool
		wantSent int
	}{
		"acknowledged first time":    {drop: 0, wantAck: true, wantSent: 1},
		"resends when packet lost":   {drop: 1, wantAck: true, wantSent: 2},
		"fails when never answered":  {drop: 100, wantAck: true, wantErr: true, wantSent: stickBroadcastAttempts},
		"does not wait for off acks": {drop: 100, wantAck: false, wantSent: 1},
	} {
		t.Run(name, func(t *testing.T) {
			ip, port, received := fakeStick(t, tc.drop)
			client, err := NewStick3Client("", port, 600*time.Millisecond, false)
			test.That(t, err, test.ShouldBeNil)

			err = client.sendBroadcast(net.IPv4(127, 0, 0, 1), packet, []net.IP{ip}, tc.wantAck)
			test.That(t, errors.Is(err, ErrStickNoAck), test.ShouldEqual, tc.wantErr)
			if !tc.wantErr {
				test.That(t, err, test.ShouldBeNil)
			}

			for range tc.wantSent {
				select {
				case got := <-received:
					test.That(t, got, test.ShouldResemble, packet)
				case <-time.After(time.Second):
					t.Fatal("packet not received")
				}
			}
			test.That(t, len(received), test.ShouldEqual, 0)
		})
	}
}

func TestStick3ConfigIPOptional(t *testing.T) {
	_, _, err := (&NicolaudieStick3Config{Color: "FF0000"}).Validate("")
	test.That(t, err, test.ShouldBeNil)

	_, err = NewStick3Client("", StickDefaultPort, time.Second, false)
	test.That(t, err, test.ShouldBeNil)
	_, err = NewStick3Client("not-an-ip", StickDefaultPort, time.Second, false)
	test.That(t, err, test.ShouldNotBeNil)
}
