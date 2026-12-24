<?php
/**
 * Removes what the plugin stored.
 *
 * @package TagProof
 */

defined( 'WP_UNINSTALL_PLUGIN' ) || exit;

delete_option( 'tagproof' );
wp_clear_scheduled_hook( 'tagproof_check_after_change' );
