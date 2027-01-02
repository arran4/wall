# Wall navigation

- **Queue** (`/`): filtered card work; individual cards retain their canonical `/cards/{id}` address. **New card** (`/new`) opens the same capture whether through a modal or direct link.
- **Groups** (`/groups`): saved-query groups at `/groups/{id}`; the exact-label collection catalogue remains at `/projects` and individual collections at `/collections/{label}`.
- **Settings** (`/settings`): account, agents, guidance and tags/labels; independent global queue and group filters, time zone, external links, schedule shortcuts and Integrity & diagnostics (including schedule integrity). The settings page links to each stable subpage. Group filter editing retains its exact group context when entering from a group.
- **Account** (`/settings/account`): sign-in credentials and factors. Invitation and OAuth authentication endpoints remain separate from ordinary page navigation.

The older read-only page addresses `/account`, `/agents`, `/guidance` and `/tags` still render the corresponding page. Form submission routes, sign-in and protocol endpoints (`/mcp`, OAuth, attachments and WebSocket updates) remain compatible; the interface links to canonical settings pages. The queue context and card permalinks are unchanged. A comment’s replacement picker is a scoped, read-only page at `/cards/{id}/posts/{post}/replacement`; actual resolution uses the existing guarded comment mutation.

**External links** (`/settings/external-links`) is a personal preference: retain existing behaviour, open ordinary external web links in a new browser tab/window, or open them in the current tab. This applies to comments, notes and external references, not internal navigation, attachments, downloads or intentional recovery/help windows. The browser controls whether a separate context is a tab or a window.
