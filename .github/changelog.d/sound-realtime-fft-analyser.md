### Added

- `pkg/sound`: add real-time `Analyser` with pure-Go radix-2 FFT (`FFTSize` 32–16384, `WindowHann`/`WindowBlackman`/`WindowRect`), exponential smoothing on a fixed `HopSize`, normalized and dB frequency spectra, time-domain waveform capture, arbitrary-range `BandEnergy`, linear `RMS`/`Peak` metering, zero-allocation `SoftwareMixer`/`SoftwareVoice` pass-through tapping, and direct `Push`/`PushMono` entry points (#4294).
