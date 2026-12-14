"""Process-wide lock that serialises canonical dataset writes.

Scheduled collection, the intraday collector and manual TDX imports all write
the same ``daily_bars`` / ``minute_bars`` tables. Taking this lock around a
write batch means two bulk upserts never stack on the database at once, which
is what keeps an import from slowing down the post-close collection (and vice
versa). Network fetches are not covered: only the write itself is serialised.
"""

from __future__ import annotations

import threading

WRITE_LOCK = threading.Lock()
