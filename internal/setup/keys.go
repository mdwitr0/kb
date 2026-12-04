package setup

import (
	"io"
	"unicode/utf8"
)

type keyEvent int

const (
	keyUnknown keyEvent = iota
	keyUp
	keyDown
	keyLeft
	keyRight
	keySpace
	keyEnter
	keyToggleAll
	keyYes
	keyNo
	keyCancel
)

// readKey decodes raw terminal input and maps physical QWERTY keys identically
// across English and Russian (ЙЦУКЕН) keyboard layouts:
//   - Physical Y = 'y'/'Y' or 'н'/'Н' -> keyYes
//   - Physical N = 'n'/'N' or 'т'/'Т' -> keyNo
//   - Physical A = 'a'/'A' or 'ф'/'Ф' -> keyToggleAll
//   - Physical Q = 'q'/'Q' or 'й'/'Й' -> keyCancel
//   - Physical J/K = 'j'/'о', 'k'/'л' -> keyDown / keyUp
func readKey(r io.Reader) (keyEvent, error) {
	var buf [4]byte
	if _, err := r.Read(buf[:1]); err != nil {
		return keyUnknown, err
	}
	b := buf[0]
	if b == 0x1b {
		var seq [2]byte
		n, _ := r.Read(seq[:])
		if n == 2 && (seq[0] == '[' || seq[0] == 'O') {
			switch seq[1] {
			case 'A':
				return keyUp, nil
			case 'B':
				return keyDown, nil
			case 'C':
				return keyRight, nil
			case 'D':
				return keyLeft, nil
			}
		}
		return keyCancel, nil
	}

	ch := rune(b)
	if b >= 0x80 {
		need := 1
		switch {
		case b&0xe0 == 0xc0:
			need = 2
		case b&0xf0 == 0xe0:
			need = 3
		case b&0xf8 == 0xf0:
			need = 4
		}
		if need > 1 {
			_, _ = io.ReadFull(r, buf[1:need])
			ch, _ = utf8.DecodeRune(buf[:need])
		}
	}

	switch ch {
	case 3, 4: // Ctrl+C, Ctrl+D
		return keyCancel, nil
	case '\r', '\n':
		return keyEnter, nil
	case ' ', '\t':
		return keySpace, nil
	case 'k', 'K', 'л', 'Л':
		return keyUp, nil
	case 'j', 'J', 'о', 'О':
		return keyDown, nil
	case 'a', 'A', 'ф', 'Ф':
		return keyToggleAll, nil
	case 'y', 'Y', 'н', 'Н':
		return keyYes, nil
	case 'n', 'N', 'т', 'Т':
		return keyNo, nil
	case 'q', 'Q', 'й', 'Й':
		return keyCancel, nil
	}
	return keyUnknown, nil
}
