package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScanBuiltinLocations(t *testing.T) {
	for _, tc := range []struct {
		prefix, target, suffix, rule string
	}{
		{"待ち時間は十秒から八秒に減った", "言うまでもなくこれは極めて重要な一歩だ", "翌日も八秒だった", "praise"},
		{"👋\r\n完成した", "これは非常に画期的な成果です", "本日はここまで", "praise"},
		{"The job finished ", "this is a truly remarkable achievement", " for everyone", "praise"},
		{"結果は", "言うまでもなく", "正しかった", "filler"},
		{"It took two hours ", "it is worth noting that", " it normally takes one", "filler"},
		{"これは非常に重要です", strings.Repeat("これは非常に重要です", 9), "", "repeat"},
		{"一次処理を実行した", "一次処理を実行した", "次に", "repeat"},
		{"It was fine", "It was fineIt was fine", "", "repeat"},
		{"It was fine ", "It was fine It was fine", " today", "repeat"},
		{"A typical response ", "typical response", " follows", "repeat"},
	} {
		src := tc.prefix + tc.target + tc.suffix
		hits := scanBuiltinHits(src)
		if len(hits) != 1 || hits[0].rule != tc.rule || hits[0].lo != len(tc.prefix) || hits[0].hi != len(src)-len(tc.suffix) {
			t.Errorf("%q: got %+v, want %s %q", src, hits, tc.rule, tc.target)
		}
	}
}

func TestScanBuiltinNegatives(t *testing.T) {
	for _, src := range []string{
		"待ち時間は十秒から八秒に減った翌日も八秒だった",
		"この成果は画期的な一歩だとは思わない",
		"「言うまでもなくこれは極めて重要な一歩だ」と書くのは避けよう",
		"“This is a groundbreaking result” is a cliché.",
		"The credit is worth noting for another reason.",
		"A version versioning scheme.",
		"overtaking taking",
		"これは画期的な一歩だろうか",
		"これは画期的な一歩だとは言い切れない",
		"試験は三回成功した試験は二回成功した",
		"Trial 1 took 1 second. Trial 2 took 2 seconds.",
		"123456123456",
		strings.Repeat("あ", 4096),
		"     ---     ---",
	} {
		if hits := scanBuiltinHits(src); len(hits) > 0 {
			t.Errorf("false positive %q: %+v", src, hits)
		}
	}
}

func TestScanBuiltinRepeatedRun(t *testing.T) {
	phrase := "待ち時間は十秒から八秒に減った言うまでもなくこれは極めて重要な一歩だ翌日も八秒だった"
	src := strings.Repeat(phrase, 500)
	hits := scanBuiltinHits(src)
	if len(hits) != 2 || hits[0].rule != "praise" || hits[1].rule != "repeat" || hits[1].lo != len(phrase) || hits[1].hi != len(src) {
		t.Fatal(hits)
	}
}

func FuzzScanBuiltinOffsets(f *testing.F) {
	f.Add("a「abc」言うまでもなくこれは極めて重要な一歩だ")
	f.Add("  abcdef abcdef abcdef")
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > draftLimit || !utf8.ValidString(src) {
			t.Skip()
		}
		end := 0
		for _, h := range scanBuiltinHits(src) {
			if h.lo < end || h.hi <= h.lo || h.hi > len(src) || !utf8.ValidString(src[h.lo:h.hi]) {
				t.Fatal(h)
			}
			end = h.hi
		}
	})
}

func BenchmarkScanBuiltin(b *testing.B) {
	for _, phrase := range []string{"x", "これは非常に重要です", "abcdefghijklmnopqrstuvwxyz", "0000000000000000000000000000000000"} {
		src := strings.Repeat(phrase, draftLimit/len(phrase))
		b.Run(phrase, func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			for b.Loop() {
				scanBuiltinHits(src)
			}
		})
	}
}
