import Foundation

/// Tells whether the agent has stopped updating its status file. Time the Mac spends asleep does not count.
public struct HeartbeatMonitor: Sendable {
    public static let limit: Duration = .seconds(60)

    private var last: (beat: Date, seen: SuspendingClock.Instant)?

    public init() {}

    public mutating func isStale(beat: Date?, now: Date, clock: SuspendingClock.Instant) -> Bool {
        guard let beat else {
            last = nil
            return false
        }
        if last == nil {
            last = (beat, clock.advanced(by: .seconds(-max(0, now.timeIntervalSince(beat)))))
        } else if last?.beat != beat {
            last = (beat, clock)
        }
        return last.map { $0.seen.duration(to: clock) > Self.limit } ?? false
    }
}
