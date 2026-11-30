package app

import (
	"strconv"
	"strings"
	"time"
)

// Room codes end in two check characters (PCP/1 §4.1), so a code typed at
// random is refused instead of opening a room. The check is public on
// purpose: it stops guessing and typos, not someone who already has a code.
// The web pages and the service compute the same (src/shared/room-code.ts):
//
//	c1 = (n + Σ (i+1)·v_i) mod 31,  c2 = (Σ 3^i·v_i) mod 31
//
// with v_i the position of each body character in roomAlphabet (for the
// characters only old codes have, i l o 0 1: base-36 value mod 31) and n the
// body's length;
// the code is body + roomAlphabet[c1] + roomAlphabet[c2].
//
// Codes from before the check move to body + check: every computer in a room
// computes the same new code, so the room moves as a whole.

const roomCheckLength = 2

// LegacyRoomsUntil: old codes (no check) are still accepted until then.
var LegacyRoomsUntil = time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)

// RoomCheck is the two check characters of a code's body.
func RoomCheck(body string) string {
	first, second, weight := len(body)%31, 0, 1
	for i := 0; i < len(body); i++ {
		value := strings.IndexByte(roomAlphabet, body[i])
		if value < 0 {
			parsed, _ := strconv.ParseInt(string(body[i]), 36, 64)
			value = int(parsed) % 31
		}
		first = (first + (i+1)*value) % 31
		second = (second + weight*value) % 31
		weight = weight * 3 % 31
	}
	return string([]byte{roomAlphabet[first], roomAlphabet[second]})
}

func plainCode(code string, min, max int) bool {
	if len(code) < min || len(code) > max {
		return false
	}
	for _, r := range code {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// ValidRoom: a code carrying its check (6–32 characters and two more).
func ValidRoom(code string) bool {
	if !plainCode(code, 8, 34) {
		return false
	}
	body := code[:len(code)-roomCheckLength]
	return RoomCheck(body) == code[len(code)-roomCheckLength:]
}

// LegacyRoom: an old code (8–32 lowercase letters and digits, no check). New
// codes are 12 characters (rooms) or 22 (share links), so a code of those
// lengths without a valid check is a mistyped new code, not an old one.
func LegacyRoom(code string) bool {
	return plainCode(code, 8, 32) && len(code) != 12 && len(code) != 22 && !ValidRoom(code)
}

// MigrateRoom is an old code's new code; a checked code is returned as it is.
func MigrateRoom(code string) string {
	if LegacyRoom(code) {
		return code + RoomCheck(code)
	}
	return code
}

// EnteredRoom is a code someone typed: checked, or an old one (the 10
// characters this program used to make) moved to its new code while old codes
// are still accepted, so a computer can join a room whose other computers have
// not updated yet. A 12-character code with a wrong check is a typo, not an
// old code. "" when it is not a code.
func EnteredRoom(code string, now time.Time) string {
	if ValidRoom(code) {
		return code
	}
	if len(code) == 10 && LegacyRoom(code) && now.Before(LegacyRoomsUntil) {
		return MigrateRoom(code)
	}
	return ""
}
