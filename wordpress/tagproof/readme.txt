=== TagProof: tracking and consent check ===
Tags: woocommerce, google analytics, meta pixel, cookie consent, tracking
Requires at least: 6.3
Tested up to: 7.2
Requires PHP: 7.4
Stable tag: 0.1.0
License: MIT
License URI: https://opensource.org/licenses/MIT

Finds broken GA4, Meta and TikTok tracking and tags that ignore the cookie banner, every day and after each update.

== Description ==

A plugin update, a new theme or a changed banner can stop your shop's tracking without any error message. You notice weeks later, when the ads get worse.

TagProof opens your shop in a real browser, like a visitor. It refuses and accepts the cookie banner, opens a product, puts it in the cart and goes as far as the checkout. It never places an order and never sends a form. Then it tells you in plain words what is wrong, why it matters and how to fix it:

* tags that run before the visitor agrees, or after they refuse
* missing "view product", "add to cart" and "checkout" events
* events counted twice, amounts without a currency
* email addresses sent to advertising tools

With one click the same check runs every day, and five minutes after a plugin, theme or WordPress update.

= You need a TagProof server =

The check runs on a TagProof server, not inside WordPress: it needs a real browser. TagProof is free and open source, and you or your agency can run the server: https://github.com/ChungKiet/tagproof

= What is sent =

The plugin contacts only the server address you type in, and only after you connect it. It sends the address of your site and, after a change, what changed (for example "plugin on: woocommerce"). No customer, order or visitor data is sent. The plugin adds nothing to the pages your visitors see.

== Installation ==

1. Upload the plugin and activate it.
2. Open Tools > TagProof, type the address and the access token of your server and save.
3. Click "Check my shop".

To keep the token out of the database, add `define( 'TAGPROOF_TOKEN', '...' );` to wp-config.php.

== Frequently Asked Questions ==

= Can it check a shop on my computer? =

Only if the server can reach it and was started with `-audit-allow-private`.

= Is this legal advice? =

No. It is a technical check of what your tags do.

== Changelog ==

= 0.1.0 =
* First version.
