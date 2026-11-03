import AppKit
import PatchMonAgentCore
import SwiftUI

@MainActor
enum MenuBarIcon {
    private static let canvas = NSSize(width: 18, height: 18)
    private static var cache: [AgentState.Badge: NSImage] = [:]

    private static let logo: NSImage? = Bundle.main.url(forResource: "MenuBarLogo", withExtension: "pdf")
        .flatMap(NSImage.init(contentsOf:))

    static func image(for state: AgentState) -> Image {
        guard let logo else { return Image(systemName: state.symbolName) }
        if let cached = cache[state.badge] { return Image(nsImage: cached) }
        let image = render(logo: logo, badge: state.badge)
        cache[state.badge] = image
        return Image(nsImage: image)
    }

    private static func render(logo: NSImage, badge: AgentState.Badge) -> NSImage {
        let height: CGFloat = 16
        let width = height * logo.size.width / logo.size.height
        let image = NSImage(size: canvas, flipped: false) { _ in
            logo.draw(in: NSRect(x: 1, y: 1, width: width, height: height))
            let context = NSGraphicsContext.current
            switch badge {
            case .none:
                break
            case .attention:
                context?.compositingOperation = .clear
                NSBezierPath(ovalIn: NSRect(x: 9.6, y: -0.4, width: 8.8, height: 8.8)).fill()
                context?.compositingOperation = .sourceOver
                NSColor.black.setFill()
                NSBezierPath(ovalIn: NSRect(x: 11, y: 1, width: 6, height: 6)).fill()
            case .off:
                let slash = NSBezierPath()
                slash.move(to: NSPoint(x: 1.5, y: 16.5))
                slash.line(to: NSPoint(x: 16.5, y: 1.5))
                slash.lineCapStyle = .round
                context?.compositingOperation = .clear
                slash.lineWidth = 4
                slash.stroke()
                context?.compositingOperation = .sourceOver
                NSColor.black.setStroke()
                slash.lineWidth = 1.6
                slash.stroke()
            }
            return true
        }
        image.isTemplate = true
        return image
    }
}
