"""Charge a card through the bank gateway, retrying on timeouts."""

import time

from gateway import GatewayTimeout, post


MAX_ATTEMPTS = 3


def charge(customer_id: str, amount_cents: int) -> dict:
    body = {"customer": customer_id, "amount": amount_cents}
    for attempt in range(1, MAX_ATTEMPTS + 1):
        try:
            return post("/v1/charges", body)
        except GatewayTimeout:
            if attempt == MAX_ATTEMPTS:
                raise
            time.sleep(0.1 * attempt)
