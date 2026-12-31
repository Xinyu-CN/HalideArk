import SwiftUI

public enum AppAppearance: String, CaseIterable, Identifiable, Sendable {
    case dark
    case light
    case system

    public var id: String { rawValue }

    public var label: String {
        switch self {
        case .dark: return "暗房深色"
        case .light: return "展厅浅色"
        case .system: return "跟随系统"
        }
    }

    public var colorScheme: ColorScheme? {
        switch self {
        case .dark: return .dark
        case .light: return .light
        case .system: return nil
        }
    }
}

public enum NoirPalette {
    // Darkroom Dark (#09090B / #0C0C0E / #141417 / #27272A)
    public static let darkPage = Color(red: 9 / 255, green: 9 / 255, blue: 11 / 255)
    public static let darkSurface = Color(red: 12 / 255, green: 12 / 255, blue: 14 / 255)
    public static let darkCard = Color(red: 20 / 255, green: 20 / 255, blue: 23 / 255)
    public static let darkBorder = Color(red: 39 / 255, green: 39 / 255, blue: 42 / 255)
    public static let darkMuted = Color(red: 161 / 255, green: 161 / 255, blue: 170 / 255)
    public static let darkText = Color(red: 250 / 255, green: 250 / 255, blue: 250 / 255)

    // Exhibition Gallery Light (#FFFFFF / #FAFAFA / #F4F4F5 / #E4E4E7)
    public static let lightPage = Color.white
    public static let lightSurface = Color(red: 250 / 255, green: 250 / 255, blue: 250 / 255)
    public static let lightCard = Color(red: 244 / 255, green: 244 / 255, blue: 245 / 255)
    public static let lightBorder = Color(red: 228 / 255, green: 228 / 255, blue: 231 / 255)
    public static let lightMuted = Color(red: 113 / 255, green: 113 / 255, blue: 122 / 255)
    public static let lightText = Color(red: 9 / 255, green: 9 / 255, blue: 11 / 255)

    // Allowed chromatic accents ONLY for multi-storage replica health indicators
    public static let statusHealthy = Color(red: 16 / 255, green: 185 / 255, blue: 129 / 255)
    public static let statusSyncing = Color(red: 245 / 255, green: 158 / 255, blue: 11 / 255)
    public static let statusAnomaly = Color(red: 244 / 255, green: 63 / 255, blue: 94 / 255)

    public static func page(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkPage : lightPage }
    public static func surface(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkSurface : lightSurface }
    public static func card(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkCard : lightCard }
    public static func border(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkBorder : lightBorder }
    public static func muted(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkMuted : lightMuted }
    public static func text(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkText : lightText }
    public static func primaryButtonBg(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkText : lightText }
    public static func primaryButtonFg(_ scheme: ColorScheme) -> Color { scheme == .dark ? darkPage : lightPage }

    public static func healthColor(for status: ReplicaStatus) -> Color {
        switch status {
        case .healthy: return statusHealthy
        case .syncing: return statusSyncing
        case .missing, .sizeMismatch, .hashCorrupted, .failed: return statusAnomaly
        }
    }

    public static func endpointHealthColor(for status: EndpointStatus, scheme: ColorScheme? = nil) -> Color {
        switch status {
        case .healthy: return statusHealthy
        case .degraded: return statusSyncing
        case .offline: return statusAnomaly
        case .unknown: return scheme == .light ? lightMuted : darkMuted
        }
    }
}

public struct NoirCardModifier: ViewModifier {
    @Environment(\.colorScheme) private var scheme
    var padding: CGFloat = 14

    public func body(content: Content) -> some View {
        content
            .padding(padding)
            .background(NoirPalette.card(scheme))
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(NoirPalette.border(scheme), lineWidth: 1)
            )
    }
}

public struct NoirPrimaryButtonStyle: ButtonStyle {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.isEnabled) private var isEnabled

    public init() {}

    public func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(NoirPalette.primaryButtonFg(scheme))
            .padding(.horizontal, 16)
            .padding(.vertical, 11)
            .background(NoirPalette.primaryButtonBg(scheme).opacity(isEnabled ? (configuration.isPressed ? 0.85 : 1.0) : 0.45))
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
    }
}

public struct NoirSecondaryButtonStyle: ButtonStyle {
    @Environment(\.colorScheme) private var scheme

    public init() {}

    public func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.medium))
            .foregroundStyle(NoirPalette.text(scheme))
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .background(NoirPalette.card(scheme).opacity(configuration.isPressed ? 0.75 : 1.0))
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(NoirPalette.border(scheme), lineWidth: 1)
            )
    }
}

public extension View {
    func noirCard(padding: CGFloat = 14) -> some View {
        modifier(NoirCardModifier(padding: padding))
    }
}

// MARK: - Deterministic Numeric Formatters

public enum HalideFormat {
    public static func bytes(_ count: Int64) -> String {
        guard count > 0 else { return "0 B" }
        let units = ["B", "KB", "MB", "GB", "TB"]
        var value = Double(count)
        var idx = 0
        while value >= 1024 && idx < units.count - 1 {
            value /= 1024
            idx += 1
        }
        return idx == 0 ? "\(count) B" : String(format: "%.1f %@", value, units[idx])
    }

    public static func duration(ms: Int?) -> String {
        guard let ms, ms > 0 else { return "00:00" }
        let totalSec = max(1, Int((Double(ms) / 1000.0).rounded()))
        let h = totalSec / 3600
        let m = (totalSec % 3600) / 60
        let s = totalSec % 60
        if h > 0 {
            return String(format: "%d:%02d:%02d", h, m, s)
        }
        return String(format: "%02d:%02d", m, s)
    }

    public static func exposure(focal: Double?, aperture: Double?, shutter: String?, iso: Int?) -> String {
        var parts: [String] = []
        if let focal, focal > 0 {
            parts.append(String(format: "%.0f mm", focal))
        }
        if let aperture, aperture > 0 {
            parts.append(String(format: "f/%.1f", aperture))
        }
        if let shutter, !shutter.isEmpty {
            parts.append(shutter)
        }
        if let iso, iso > 0 {
            parts.append("ISO \(iso)")
        }
        return parts.joined(separator: "  ")
    }

    private static let dateTimeLock = NSLock()
    nonisolated(unsafe) private static let dateTimeFormatter: DateFormatter = {
        let fmt = DateFormatter()
        fmt.locale = Locale(identifier: "en_US_POSIX")
        fmt.dateFormat = "yyyy-MM-dd HH:mm"
        return fmt
    }()

    public static func dateTime(_ date: Date?) -> String {
        guard let date else { return "-" }
        return dateTimeLock.withLock { dateTimeFormatter.string(from: date) }
    }
}
