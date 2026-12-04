import CoreGraphics

/// Soft, rounded arrowhead with a cool gradient, white rim and glow.
/// Drawn in a flipped (y-down) context with the tip at the origin.
enum GlassPointerRenderer {
    static func draw(
        in context: CGContext,
        point: CGPoint,
        tilt: CGFloat,
        pulse: CGFloat,
        opacity: CGFloat = 1,
        scale: CGFloat = 1.1,
        hue: CGFloat? = nil
    ) {
        let path = pointerPath()
        let pressScale = 1 - (pulse * 0.10)

        context.saveGState()
        context.setAllowsAntialiasing(true)
        context.translateBy(x: point.x, y: point.y)
        context.rotate(by: tilt * 0.6)
        context.scaleBy(x: scale * pressScale, y: scale * pressScale)
        context.setAlpha(opacity)
        context.beginTransparencyLayer(auxiliaryInfo: nil)

        // Outer glow + a faint contact shadow so it reads on light backgrounds.
        context.saveGState()
        context.setShadow(offset: CGSize(width: 0, height: 2), blur: 5, color: CGColor(red: 0.05, green: 0.08, blue: 0.20, alpha: 0.30))
        context.addPath(path)
        context.setFillColor(CGColor(red: 1, green: 1, blue: 1, alpha: 1))
        context.fillPath()
        context.restoreGState()

        context.saveGState()
        context.setShadow(offset: .zero, blur: 14 + (pulse * 10), color: glowColor(hue: hue, alpha: 0.55 + (pulse * 0.25)))
        context.addPath(path)
        context.setFillColor(CGColor(red: 1, green: 1, blue: 1, alpha: 1))
        context.fillPath()
        context.restoreGState()

        // Gradient body, inset inside the white rim.
        context.saveGState()
        context.addPath(path)
        context.clip()
        let space = CGColorSpaceCreateDeviceRGB()
        let colors = (hue.map(agentGradient) ?? [
            CGColor(red: 0.10, green: 0.58, blue: 1.00, alpha: 1),
            CGColor(red: 0.42, green: 0.42, blue: 1.00, alpha: 1),
            CGColor(red: 0.96, green: 0.52, blue: 0.86, alpha: 1)
        ]) as CFArray
        if let gradient = CGGradient(colorsSpace: space, colors: colors, locations: [0, 0.55, 1]) {
            context.drawLinearGradient(gradient, start: CGPoint(x: 2, y: 2), end: CGPoint(x: 24, y: 24), options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
        }
        // Glassy highlight.
        let highlight = [
            CGColor(red: 1, green: 1, blue: 1, alpha: 0.45),
            CGColor(red: 1, green: 1, blue: 1, alpha: 0)
        ] as CFArray
        if let gradient = CGGradient(colorsSpace: space, colors: highlight, locations: [0, 1]) {
            context.drawRadialGradient(gradient, startCenter: CGPoint(x: 9, y: 8), startRadius: 0, endCenter: CGPoint(x: 9, y: 8), endRadius: 8, options: [])
        }
        context.restoreGState()

        context.addPath(path)
        context.setStrokeColor(CGColor(red: 1, green: 1, blue: 1, alpha: 0.96))
        context.setLineWidth(2.4)
        context.setLineJoin(.round)
        context.strokePath()

        context.endTransparencyLayer()
        context.restoreGState()
    }

    /// Same look, rotated around the color wheel so each agent has its own cursor.
    private static func agentGradient(hue: CGFloat) -> [CGColor] {
        [
            hsb(hue, 0.90, 1.00),
            hsb(hue + 0.07, 0.65, 1.00),
            hsb(hue + 0.22, 0.45, 1.00)
        ]
    }

    private static func glowColor(hue: CGFloat?, alpha: CGFloat) -> CGColor {
        guard let hue else {
            return CGColor(red: 0.35, green: 0.55, blue: 1.0, alpha: alpha)
        }
        return hsb(hue, 0.70, 1.0, alpha: alpha)
    }

    private static func hsb(_ h: CGFloat, _ s: CGFloat, _ b: CGFloat, alpha: CGFloat = 1) -> CGColor {
        let hue = (h.truncatingRemainder(dividingBy: 1) + 1).truncatingRemainder(dividingBy: 1) * 6
        let c = b * s
        let x = c * (1 - abs(hue.truncatingRemainder(dividingBy: 2) - 1))
        let m = b - c
        let (r, g, bl): (CGFloat, CGFloat, CGFloat)
        switch Int(hue) {
        case 0: (r, g, bl) = (c, x, 0)
        case 1: (r, g, bl) = (x, c, 0)
        case 2: (r, g, bl) = (0, c, x)
        case 3: (r, g, bl) = (0, x, c)
        case 4: (r, g, bl) = (x, 0, c)
        default: (r, g, bl) = (c, 0, x)
        }
        return CGColor(red: r + m, green: g + m, blue: bl + m, alpha: alpha)
    }

    /// Rounded triangle pointing up-left with a gently concave back edge.
    static func pointerPath() -> CGPath {
        let tip = CGPoint(x: 0, y: 0)
        let right = CGPoint(x: 27, y: 10)
        let notch = CGPoint(x: 15.5, y: 15.5)
        let bottom = CGPoint(x: 10, y: 27)

        let path = CGMutablePath()
        path.move(to: CGPoint(x: (tip.x + right.x) / 2, y: (tip.y + right.y) / 2))
        path.addArc(tangent1End: right, tangent2End: notch, radius: 4.5)
        path.addArc(tangent1End: notch, tangent2End: bottom, radius: 9)
        path.addArc(tangent1End: bottom, tangent2End: tip, radius: 4.5)
        path.addArc(tangent1End: tip, tangent2End: right, radius: 3)
        path.closeSubpath()
        return path
    }
}
