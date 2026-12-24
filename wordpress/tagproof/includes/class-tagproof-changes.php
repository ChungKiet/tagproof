<?php
/**
 * Asks for a new check after changes that often break tracking.
 *
 * @package TagProof
 */

defined( 'ABSPATH' ) || exit;

/**
 * Watches plugin and theme changes and calls the project's deploy hook.
 */
class TagProof_Changes {

	const EVENT = 'tagproof_check_after_change';

	/** Updates often come in a row, and caches need a moment: one check covers them all. */
	const DELAY = 300;

	public static function register(): void {
		add_action( 'upgrader_process_complete', array( __CLASS__, 'updated' ), 10, 2 );
		add_action( 'activated_plugin', array( __CLASS__, 'plugin_on' ) );
		add_action( 'deactivated_plugin', array( __CLASS__, 'plugin_off' ) );
		add_action( 'switch_theme', array( __CLASS__, 'theme' ) );
		add_action( self::EVENT, array( __CLASS__, 'check' ) );
	}

	/**
	 * After an update or installation.
	 *
	 * @param mixed $upgrader Not used.
	 * @param array $info     What was updated.
	 */
	public static function updated( $upgrader, $info ): void {
		$type = isset( $info['type'] ) ? (string) $info['type'] : '';
		if ( 'update' !== ( $info['action'] ?? '' ) || ! in_array( $type, array( 'plugin', 'theme', 'core' ), true ) ) {
			return; // Installing alone changes nothing yet; translations never do.
		}
		self::later( $type . ' update' );
	}

	public static function plugin_on( $plugin ): void {
		self::later( 'plugin on: ' . dirname( (string) $plugin ) );
	}

	public static function plugin_off( $plugin ): void {
		if ( 0 !== strpos( (string) $plugin, 'tagproof/' ) ) {
			self::later( 'plugin off: ' . dirname( (string) $plugin ) );
		}
	}

	public static function theme( $name ): void {
		self::later( 'theme: ' . $name );
	}

	private static function later( string $why ): void {
		if ( '' === TagProof_Client::settings()['deploy'] ) {
			return;
		}
		wp_clear_scheduled_hook( self::EVENT );
		wp_schedule_single_event( time() + self::DELAY, self::EVENT );
		TagProof_Client::save( array( 'reason' => $why ) );
	}

	public static function check(): void {
		$s = TagProof_Client::settings();
		if ( '' === $s['server'] || '' === $s['deploy'] ) {
			return;
		}
		// The hook's address carries its own secret; the access token is not sent.
		wp_remote_post(
			$s['server'] . $s['deploy'],
			array(
				'timeout'     => 15,
				'redirection' => 0,
				'headers'     => array( 'Content-Type' => 'application/json' ),
				'body'        => wp_json_encode( array( 'ref' => $s['reason'] ?? '' ) ),
			)
		);
	}
}
