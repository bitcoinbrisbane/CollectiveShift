// Package ml holds small, dependency-free models. LogReg predicts P(price up over horizon)
// from aggregate sentiment features; it is retrained by the worker as outcomes mature.
package ml

import (
	"encoding/json"
	"math"
)

type LogReg struct {
	Weights []float64 `json:"weights"`
	Bias    float64   `json:"bias"`
	Mean    []float64 `json:"mean"`
	Std     []float64 `json:"std"`
	Samples int       `json:"samples"`
}

type Sample struct {
	X []float64
	Y float64 // 1 = up, 0 = down
}

func sigmoid(z float64) float64 { return 1 / (1 + math.Exp(-z)) }

// Train fits with batch gradient descent and L2 regularisation on standardised features.
func Train(samples []Sample, epochs int, lr, l2 float64) *LogReg {
	if len(samples) == 0 {
		return nil
	}
	d := len(samples[0].X)
	m := &LogReg{Weights: make([]float64, d), Mean: make([]float64, d), Std: make([]float64, d), Samples: len(samples)}
	n := float64(len(samples))
	for _, s := range samples {
		for j, v := range s.X {
			m.Mean[j] += v / n
		}
	}
	for _, s := range samples {
		for j, v := range s.X {
			m.Std[j] += (v - m.Mean[j]) * (v - m.Mean[j]) / n
		}
	}
	for j := range m.Std {
		m.Std[j] = math.Sqrt(m.Std[j])
		if m.Std[j] < 1e-9 {
			m.Std[j] = 1
		}
	}
	xs := make([][]float64, len(samples))
	for i, s := range samples {
		xs[i] = m.scale(s.X)
	}
	for e := 0; e < epochs; e++ {
		gw := make([]float64, d)
		var gb float64
		for i, s := range samples {
			err := sigmoid(dot(m.Weights, xs[i])+m.Bias) - s.Y
			for j := range gw {
				gw[j] += err * xs[i][j] / n
			}
			gb += err / n
		}
		for j := range m.Weights {
			m.Weights[j] -= lr * (gw[j] + l2*m.Weights[j])
		}
		m.Bias -= lr * gb
	}
	return m
}

func (m *LogReg) Predict(x []float64) float64 {
	return sigmoid(dot(m.Weights, m.scale(x)) + m.Bias)
}

func (m *LogReg) scale(x []float64) []float64 {
	out := make([]float64, len(x))
	for j, v := range x {
		out[j] = (v - m.Mean[j]) / m.Std[j]
	}
	return out
}

func (m *LogReg) Marshal() ([]byte, error) { return json.Marshal(m) }

func Unmarshal(b []byte) (*LogReg, error) {
	var m LogReg
	return &m, json.Unmarshal(b, &m)
}

func dot(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}
