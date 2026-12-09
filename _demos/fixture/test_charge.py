import unittest
from unittest import mock

import charge
from gateway import GatewayTimeout


class ChargeTest(unittest.TestCase):
    def test_retries_on_timeout(self):
        ok = {"id": "ch_1"}
        with mock.patch.object(charge, "post", side_effect=[GatewayTimeout(), ok]) as post:
            self.assertEqual(charge.charge("cus_1", 500), ok)
        self.assertEqual(post.call_count, 2)


if __name__ == "__main__":
    unittest.main()
