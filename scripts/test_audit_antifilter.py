import unittest

from scripts.audit_antifilter import analyze, is_domain, normalize_domain


class AntifilterAuditTests(unittest.TestCase):
    def test_accepts_plain_ascii_domains_and_deduplicates(self):
        result = analyze(b"Example.COM\nexample.com.\nsub.example.org\n")
        self.assertEqual(result.data_lines, 3)
        self.assertEqual(result.unique_domains, 2)
        self.assertEqual(result.duplicates, 1)
        self.assertEqual(result.invalid, 0)

    def test_rejects_urls_ips_wildcards_and_unicode(self):
        payload = (
            b"https://example.org/path\n"
            + b"192.0.2.1\n"
            + b"*.example.org\n"
            + "пример.рф\n".encode("utf-8")
        )
        result = analyze(payload)
        self.assertEqual(result.invalid, 4)
        self.assertEqual(result.url_like, 1)
        self.assertEqual(result.ip_like, 1)
        self.assertEqual(result.wildcard_like, 1)
        self.assertEqual(result.invalid_reasons["url"], 1)
        self.assertEqual(result.invalid_reasons["ip-address"], 1)
        self.assertEqual(result.invalid_reasons["wildcard-or-cidr-syntax"], 1)
        self.assertEqual(result.invalid_reasons["non-ascii-or-idn"], 1)

    def test_ignores_comments_and_blank_lines(self):
        result = analyze(b"# comment\n\nexample.org\n")
        self.assertEqual(result.comments, 1)
        self.assertEqual(result.blank_lines, 1)
        self.assertEqual(result.unique_domains, 1)

    def test_rejects_empty_and_oversized_input(self):
        with self.assertRaises(ValueError):
            analyze(b"")
        with self.assertRaises(ValueError):
            analyze(b"x" * (50 * 1024 * 1024 + 1))

    def test_domain_rules_match_conservative_ascii_policy(self):
        self.assertTrue(is_domain("a.example.org"))
        self.assertTrue(is_domain("EXAMPLE.ORG."))
        self.assertTrue(is_domain("localhost"))
        self.assertTrue(is_domain("пример.рф"))
        self.assertEqual(normalize_domain("пример.рф"), "xn--e1afmkfd.xn--p1ai")
        idn_result = analyze("пример.рф\nxn--e1afmkfd.xn--p1ai\n".encode("utf-8"))
        self.assertEqual(idn_result.unique_domains, 1)
        self.assertEqual(idn_result.duplicates, 1)
        self.assertFalse(is_domain("https://example.org"))
        self.assertFalse(is_domain("*.example.org"))
        self.assertFalse(is_domain("пример.рф"))


if __name__ == "__main__":
    unittest.main()
