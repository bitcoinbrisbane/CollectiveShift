// Package sentiment scores crypto posts with a domain lexicon (v1 baseline).
// The interface lets a transformer model (e.g. a fine-tuned FinBERT/CryptoBERT sidecar)
// replace it later without touching the signal pipeline.
package sentiment

import (
	"math"
	"regexp"
	"strings"
	"unicode"
)

type Scorer interface {
	// Score returns sentiment in [-1, 1].
	Score(text string) float64
}

// Mention is one (post, asset) pair.
type Mention struct {
	Asset string
	Score float64
}

var lexicon = map[string]float64{
	// bullish
	"bullish": 2.5, "bull": 1.5, "moon": 2, "mooning": 2.5, "pump": 1.5, "pumping": 2, "breakout": 2,
	"rally": 2, "rip": 1.5, "send": 1, "sending": 1.5, "ath": 2, "accumulate": 1.5, "accumulating": 1.5,
	"buy": 1.5, "buying": 1.5, "bought": 1.2, "long": 1.5, "longing": 1.5, "higher": 1, "up": 0.5,
	"undervalued": 2, "strong": 1.2, "support": 0.8, "bottom": 1, "bottomed": 1.5, "reversal": 0.8,
	"adoption": 1.2, "inflows": 1.5, "approved": 1.5, "approval": 1.2, "upgrade": 1, "gm": 0.3,
	"hodl": 1, "hold": 0.5, "wagmi": 1.5, "lfg": 1.5, "golden": 1, "squeeze": 1, "green": 1,
	// bearish
	"bearish": -2.5, "bear": -1.5, "dump": -2, "dumping": -2.5, "crash": -3, "crashing": -3,
	"sell": -1.5, "selling": -1.5, "sold": -1.2, "short": -1.5, "shorting": -1.5, "lower": -1,
	"down": -0.5, "overvalued": -2, "weak": -1.2, "resistance": -0.5, "top": -1, "topped": -1.5,
	"rug": -3, "rugged": -3, "scam": -3, "hack": -2.5, "hacked": -3, "exploit": -2.5, "outflows": -1.5,
	"liquidated": -2, "liquidation": -1.5, "capitulation": -2, "rejected": -1.5, "fud": -1,
	"ngmi": -1.5, "rekt": -2, "red": -1, "bubble": -1.5, "death": -2, "delisted": -2.5, "lawsuit": -2,
	"sec": -0.5, "ban": -2, "banned": -2.5, "insolvent": -3, "bleeding": -2, "panic": -2,
}

var emojis = map[string]float64{
	"🚀": 2, "🌕": 2, "📈": 1.5, "🟢": 1, "💎": 1, "🔥": 0.8, "🐂": 1.5,
	"📉": -1.5, "🔴": -1, "🩸": -2, "💀": -1.5, "🐻": -1.5, "⚠️": -1,
}

var negators = map[string]bool{"not": true, "no": true, "never": true, "isn't": true, "isnt": true,
	"don't": true, "dont": true, "won't": true, "wont": true, "aint": true, "ain't": true, "without": true}

var intensifiers = map[string]float64{"very": 1.3, "extremely": 1.6, "super": 1.4, "massive": 1.5,
	"huge": 1.4, "insanely": 1.6, "so": 1.2, "really": 1.2}

// Lexicon is a VADER-style scorer tuned for crypto slang.
type Lexicon struct{}

func (Lexicon) Score(text string) float64 {
	lower := strings.ToLower(text)
	var sum float64
	for e, v := range emojis {
		sum += v * float64(strings.Count(text, e))
	}
	words := tokenize(lower)
	for i, w := range words {
		v, ok := lexicon[w]
		if !ok {
			continue
		}
		for j := max(0, i-3); j < i; j++ {
			if negators[words[j]] {
				v *= -0.75
				break
			}
		}
		if i > 0 {
			if m, ok := intensifiers[words[i-1]]; ok {
				v *= m
			}
		}
		sum += v
	}
	if strings.Count(text, "!") > 0 && sum != 0 {
		sum *= 1 + 0.05*math.Min(float64(strings.Count(text, "!")), 4)
	}
	// Normalise into [-1,1] (VADER's alpha=15).
	return sum / math.Sqrt(sum*sum+15)
}

func tokenize(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '$')
	})
}

var cashtag = regexp.MustCompile(`\$([A-Za-z]{2,6})\b`)

// Aliases maps common names to tickers.
var Aliases = map[string]string{
	"bitcoin": "BTC", "btc": "BTC", "sats": "BTC",
	"ethereum": "ETH", "eth": "ETH", "ether": "ETH",
	"solana": "SOL", "sol": "SOL",
	"xrp": "XRP", "ripple": "XRP",
	"cardano": "ADA", "ada": "ADA",
	"dogecoin": "DOGE", "doge": "DOGE",
	"chainlink": "LINK",
}

// Assets extracts the tracked tickers mentioned in a post.
func Assets(text string, tracked map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		t = strings.ToUpper(t)
		if tracked[t] && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, m := range cashtag.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, w := range tokenize(strings.ToLower(text)) {
		if t, ok := Aliases[strings.TrimPrefix(w, "$")]; ok {
			add(t)
		}
	}
	return out
}

// Analyse scores a post once and attributes the score to every tracked asset it mentions.
func Analyse(s Scorer, text string, tracked map[string]bool) []Mention {
	assets := Assets(text, tracked)
	if len(assets) == 0 {
		return nil
	}
	score := s.Score(text)
	out := make([]Mention, len(assets))
	for i, a := range assets {
		out[i] = Mention{Asset: a, Score: score}
	}
	return out
}
