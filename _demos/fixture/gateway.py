"""Stub of the bank gateway client."""


class GatewayTimeout(Exception):
    pass


def post(path: str, body: dict, headers: dict | None = None) -> dict:
    raise NotImplementedError("network call")
