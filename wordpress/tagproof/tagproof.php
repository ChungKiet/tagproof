<?php
/**
 * Plugin Name:       TagProof: tracking and consent check
 * Plugin URI:        https://github.com/ChungKiet/tagproof
 * Description:       Checks what your shop sends to GA4, Meta and TikTok and whether tags wait for cookie consent. Repeats the check every day and after each plugin or theme change.
 * Version:           0.1.0
 * Requires at least: 6.3
 * Requires PHP:      7.4
 * License:           MIT
 * License URI:       https://opensource.org/licenses/MIT
 * Text Domain:       tagproof
 *
 * @package TagProof
 */

defined( 'ABSPATH' ) || exit;

define( 'TAGPROOF_VERSION', '0.1.0' );

require_once __DIR__ . '/includes/class-tagproof-client.php';
require_once __DIR__ . '/includes/class-tagproof-changes.php';

TagProof_Changes::register();

if ( is_admin() ) {
	require_once __DIR__ . '/includes/class-tagproof-admin.php';
	TagProof_Admin::register();
}

register_deactivation_hook(
	__FILE__,
	static function () {
		wp_clear_scheduled_hook( TagProof_Changes::EVENT );
	}
);
