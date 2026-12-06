package main

import (
	"bytes"
	"fmt"
	"io"
	"math"

	"go.yaml.in/yaml/v3"
)

const difficultyURI = "asset:data/difficulty.yaml"

type difficultyFile struct {
	Version       int     `yaml:"version"`
	StartSpeed    float64 `yaml:"startSpeed"`
	SpeedStep     float64 `yaml:"speedStep"`
	Gap           float64 `yaml:"gap"`
	ObstacleWidth float64 `yaml:"obstacleWidth"`
}

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func parseDifficulty(data []byte) (difficulty, error) {
	var f difficultyFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return difficulty{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return difficulty{}, fmt.Errorf("difficulty: unexpected trailing YAML document")
		}
		return difficulty{}, err
	}
	if f.Version != 1 {
		return difficulty{}, fmt.Errorf("difficulty: unsupported version %d", f.Version)
	}
	if !isFinite(f.StartSpeed) || !isFinite(f.SpeedStep) || !isFinite(f.Gap) || !isFinite(f.ObstacleWidth) {
		return difficulty{}, fmt.Errorf("difficulty: values must be finite")
	}
	if f.StartSpeed <= 0 || f.SpeedStep < 0 || f.Gap <= 0 || f.ObstacleWidth <= 0 {
		return difficulty{}, fmt.Errorf("difficulty: values must be positive")
	}
	return difficulty{StartSpeed: f.StartSpeed, SpeedStep: f.SpeedStep, Gap: f.Gap, ObstacleWidth: f.ObstacleWidth}, nil
}
