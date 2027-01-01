# Agent Note: LinkStats RTT below the clock's step

Status: implemented

## Problem

`TestUDPLinkStatsPingPongLossAndMalformedGuards` and `TestWebTransportLinkStats` timed out on Windows CI waiting for `LinkStats.RTT > 0` on loopback. Go's monotonic clock on Windows reads the system's interrupt time, which moves in steps of half a millisecond or more, while a loopback round trip takes a fraction of that. The ping timer fires just after a step, so nearly every ping and its pong fall within one step and measure zero. `rttEstimator` accepted the zero as a sample, but in `LinkStats` zero also means that nothing was measured: `ClientWorld` and the `ElectLowestRTT` host election read it that way, so the fastest peers looked unmeasured for good. A rare nonzero sample made the tests pass on other runs, and integer smoothing then decayed it back towards zero.

## Decision

`rttEstimator.sample` counts a round trip as at least `minMeasuredRTT`, one microsecond, which is also the unit host migration's checkpoint carries. Zero in `LinkStats.RTT` now only means that no round trip was measured. `TestRTTEstimatorAndPingTrackerGuards` feeds zero-length round trips, so it fails on every platform without the floor.

`RelayTransport.LinkStats` applies the same floor to the smoothed round trip of its reliable stream, which keeps its zero-length samples for the retransmission timeout. `TestRelayTransportReportsARoundTripBelowTheClocksStep` holds it to that.

The congestion controller keeps ignoring zero-length round trips in `rateController.onRTT`: the floor would become its baseline `minRTT` and shrink the bandwidth-delay product it derives its window from.

## Alternatives considered

- Accept a zero RTT in the tests: the value would still look unmeasured to `ClientWorld`, host election and games.
- Add a `Sampled` field to `LinkStats`: every reader would have to check two fields for what one can say.
- Time pings with `QueryPerformanceCounter`: it needs a Windows system call beside `time.Now` in every transport, for a precision no reader of `LinkStats` needs.

## Consequences

On Windows, a link faster than the clock's step reports an RTT near one microsecond rather than its real length, which the clock cannot tell. Links slower than the step are unaffected.
