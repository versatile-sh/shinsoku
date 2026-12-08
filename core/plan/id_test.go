package plan

import (
	"math/rand/v2"
	"regexp"
	"testing"
)

func TestTheStepIDCheckAcceptsExactlyThePatternItReplaced(t *testing.T) {
	pattern := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._#-]*$`)
	alphabet := []byte("aZ09:._#-/ !é\x00")
	r := rand.New(rand.NewPCG(3, 4))
	for range 200000 {
		b := make([]byte, r.IntN(6))
		for i := range b {
			b[i] = alphabet[r.IntN(len(alphabet))]
		}
		if id := string(b); validID(id) != pattern.MatchString(id) {
			t.Fatalf("%q: check %v, pattern %v", id, validID(id), pattern.MatchString(id))
		}
	}
}
