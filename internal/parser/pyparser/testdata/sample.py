import os

MAX_RETRIES = 3
_CACHE = {}


@retry(times=2)
def fetch(url: str) -> bytes:
    """Fetches a page.

    More detail.
    """
    return b""


async def _parse_header(raw):
    return raw


class Client(Base):
    """Talks to the page service."""

    def __init__(self, url):
        self.url = url

    @property
    def name(self) -> str:
        return "x"
