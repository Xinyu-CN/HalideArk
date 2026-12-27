import SwiftUI

// MARK: - Noir Shared Input & Chrome Modifiers

public struct NoirInputFieldModifier: ViewModifier {
    @Environment(\.colorScheme) private var scheme

    public init() {}

    public func body(content: Content) -> some View {
        content
            .font(.subheadline)
            .monospacedDigit()
            .foregroundStyle(NoirPalette.text(scheme))
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .background(NoirPalette.surface(scheme))
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(NoirPalette.border(scheme), lineWidth: 1)
            )
    }
}

public extension View {
    func noirInputField() -> some View {
        modifier(NoirInputFieldModifier())
    }
}

// MARK: - Monochrome Filter Pill

public struct NoirFilterPill: View {
    @Environment(\.colorScheme) private var scheme
    let title: String
    let count: Int?
    let isSelected: Bool
    let action: () -> Void

    public init(title: String, count: Int? = nil, isSelected: Bool, action: @escaping () -> Void) {
        self.title = title
        self.count = count
        self.isSelected = isSelected
        self.action = action
    }

    public var body: some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Text(title)
                    .monospacedDigit()
                    .font(.caption.weight(isSelected ? .semibold : .medium))
                if let count {
                    Text("\(count)")
                        .font(.caption2.weight(.medium))
                        .monospacedDigit()
                        .opacity(0.8)
                }
            }
            .foregroundStyle(isSelected ? NoirPalette.primaryButtonFg(scheme) : NoirPalette.text(scheme))
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .background(isSelected ? NoirPalette.primaryButtonBg(scheme) : NoirPalette.card(scheme))
            .clipShape(.rect(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(isSelected ? NoirPalette.primaryButtonBg(scheme) : NoirPalette.border(scheme), lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
    }
}

// MARK: - Monochrome Pill Tag

public struct NoirMonoBadge: View {
    @Environment(\.colorScheme) private var scheme
    let text: String
    var statusColor: Color?

    public init(_ text: String, statusColor: Color? = nil) {
        self.text = text
        self.statusColor = statusColor
    }

    public var body: some View {
        HStack(spacing: 5) {
            if let statusColor {
                Circle()
                    .fill(statusColor)
                    .frame(width: 6, height: 6)
            }
            Text(text)
                .font(.caption2.weight(.medium))
                .monospacedDigit()
                .foregroundStyle(statusColor ?? NoirPalette.text(scheme))
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 4)
        .background(NoirPalette.surface(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(statusColor?.opacity(0.45) ?? NoirPalette.border(scheme), lineWidth: 1)
        )
    }
}

// MARK: - Inline Error Banner

public struct NoirInlineErrorBanner: View {
    @Environment(\.colorScheme) private var scheme
    let message: String

    public init(message: String) {
        self.message = message
    }

    public var body: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle")
                .font(.caption.weight(.semibold))
                .foregroundStyle(NoirPalette.text(scheme))
                .padding(.top, 1)

            Text(message)
                .monospacedDigit()
                .font(.caption)
                .foregroundStyle(NoirPalette.text(scheme))
                .fixedSize(horizontal: false, vertical: true)

            Spacer(minLength: 0)
        }
        .padding(12)
        .background(NoirPalette.card(scheme))
        .clipShape(.rect(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(NoirPalette.border(scheme), lineWidth: 1)
        )
    }
}

// MARK: - Empty State

public struct NoirEmptyStateView: View {
    @Environment(\.colorScheme) private var scheme
    let systemImage: String
    let title: String
    let subtitle: String

    public init(systemImage: String, title: String, subtitle: String) {
        self.systemImage = systemImage
        self.title = title
        self.subtitle = subtitle
    }

    public var body: some View {
        VStack(spacing: 10) {
            Image(systemName: systemImage)
                .font(.title2.weight(.light))
                .foregroundStyle(NoirPalette.muted(scheme))
            Text(title)
                .font(.subheadline.weight(.medium))
                .foregroundStyle(NoirPalette.text(scheme))
            Text(subtitle)
                .font(.caption)
                .foregroundStyle(NoirPalette.muted(scheme))
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 36)
        .padding(.horizontal, 20)
        .noirCard()
    }
}

// MARK: - Native SwiftUI Wrapping Flow Layout (Zero Third-Party Deps)

public struct NoirFlowLayout: Layout {
    public var horizontalSpacing: CGFloat
    public var verticalSpacing: CGFloat

    public init(horizontalSpacing: CGFloat = 8, verticalSpacing: CGFloat = 8) {
        self.horizontalSpacing = horizontalSpacing
        self.verticalSpacing = verticalSpacing
    }

    public func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        let maxWidth = proposal.width ?? .greatestFiniteMagnitude
        var currentX: CGFloat = 0
        var currentY: CGFloat = 0
        var rowHeight: CGFloat = 0
        var totalWidth: CGFloat = 0

        for subview in subviews {
            let size = subview.sizeThatFits(.unspecified)
            if currentX + size.width > maxWidth, currentX > 0 {
                currentX = 0
                currentY += rowHeight + verticalSpacing
                rowHeight = 0
            }
            totalWidth = max(totalWidth, currentX + size.width)
            rowHeight = max(rowHeight, size.height)
            currentX += size.width + horizontalSpacing
        }

        return CGSize(width: totalWidth, height: currentY + rowHeight)
    }

    public func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        var currentX = bounds.minX
        var currentY = bounds.minY
        var rowHeight: CGFloat = 0

        for subview in subviews {
            let size = subview.sizeThatFits(.unspecified)
            if currentX + size.width > bounds.maxX, currentX > bounds.minX {
                currentX = bounds.minX
                currentY += rowHeight + verticalSpacing
                rowHeight = 0
            }
            subview.place(
                at: CGPoint(x: currentX, y: currentY),
                proposal: ProposedViewSize(width: size.width, height: size.height)
            )
            rowHeight = max(rowHeight, size.height)
            currentX += size.width + horizontalSpacing
        }
    }
}
