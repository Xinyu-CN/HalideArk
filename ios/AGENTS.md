# HalideArk iOS Engineering Contract (ios/AGENTS.md)

This file governs the native SwiftUI iPhone client (`HalideArkApp`) inside `ios/`.

## 1. Tooling & Agent Constraints
- Strictly NEVER invoke external `codex` CLI or non-Antigravity agent CLIs.
- Always generate `ios/HalideArkApp.xcodeproj` via `xcodegen generate` from `ios/project.yml`. Never hand-edit `.pbxproj`.
- Target platform: iOS 17.0+, Swift 6.0 (`SWIFT_STRICT_CONCURRENCY: complete`).
- Use `DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer` when invoking `xcodebuild` or `xcrun simctl`.

## 2. Architecture & Concurrency Rules
- Use `async/await`, `actor`, and `@MainActor @Observable`.
- All API DTOs in `Shared/Models.swift` must be `Sendable`, `Codable`.
- Never pass non-Sendable SwiftData `@Model` instances across actor boundaries; pass immutable `Sendable` snapshots.
- Persist `access_token`, `refresh_token`, and server URL credentials in iOS `Keychain` (`Security` framework). Never store tokens in `UserDefaults`.
- Read original media bytes directly via `PHAssetResourceManager` streaming to disk. Never re-encode originals through `UIImage`.

## 3. Native UI & Noir Darkroom Visual Redlines
- ZERO third-party UI or modal libraries. Use 100% Apple native `SwiftUI`, `SF Symbols`, `PhotosUI`/`PhotoKit`, `AVKit`, `SwiftData`.
- Default theme: Darkroom Dark (`#09090B` background, `#141417` card, `#27272A` border, `#FAFAFA` / `#09090B` inverted primary buttons), with Light Gallery (`#FFFFFF`, `#F4F4F5`, `#E4E4E7`) and System theme selector in Settings.
- Corner radius: `.clipShape(.rect(cornerRadius: 12, style: .continuous))` for cards, thumbnails, buttons, and panels.
- Color ban: Except multi-storage replica health dots/badges (emerald `HEALTHY`, amber `SYNCING`, rose anomalies), gradients, colored buttons, and decorative saturated accents are prohibited.
- Zero emojis anywhere in UI copy, comments, logs, or commit messages.
- Apply `.monospacedDigit()` to every numeric value (file size, duration, focal length, aperture, shutter speed, ISO, replica counts, latency, timestamps).

## 4. Worktree Ownership
- Frozen Phase 0 (`main`): `ios/AGENTS.md`, `ios/Contracts/**`, `ios/project.yml`, `ios/HalideArkApp/Shared/**`.
- Subagent 1 (`feat/ios-core`): `ios/HalideArkApp/Core/**`, `ios/HalideArkAppTests/**`.
- Subagent 2 (`feat/ios-ui`): `ios/HalideArkApp/Features/**`, `ios/HalideArkApp/App/**`.
- Subagent 3 (`feat/backend-ios-docking`): `contracts/**`, `backend/{internal,tests}/**`.
