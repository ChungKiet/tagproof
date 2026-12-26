<?php
/**
 * The page under Tools > TagProof.
 *
 * @package TagProof
 */

defined( 'ABSPATH' ) || exit;

/**
 * Settings, the audit and the daily check.
 */
class TagProof_Admin {

	const PAGE = 'tagproof';

	public static function register(): void {
		add_action( 'admin_menu', array( __CLASS__, 'menu' ) );
		foreach ( array( 'save', 'audit', 'monitor', 'stop' ) as $act ) {
			add_action( 'admin_post_tagproof_' . $act, array( __CLASS__, 'handle_' . $act ) );
		}
		add_filter( 'plugin_action_links_tagproof/tagproof.php', array( __CLASS__, 'links' ) );
	}

	public static function menu(): void {
		add_management_page( 'TagProof', 'TagProof', 'manage_options', self::PAGE, array( __CLASS__, 'page' ) );
	}

	public static function links( array $links ): array {
		array_unshift( $links, '<a href="' . esc_url( self::url() ) . '">' . esc_html__( 'Check my shop', 'tagproof' ) . '</a>' );
		return $links;
	}

	private static function url(): string {
		return admin_url( 'tools.php?page=' . self::PAGE );
	}

	/** Every form comes through here: who, and from which page. */
	private static function guard( string $act ): void {
		if ( ! current_user_can( 'manage_options' ) ) {
			wp_die( esc_html__( 'You are not allowed to do this.', 'tagproof' ), '', array( 'response' => 403 ) );
		}
		check_admin_referer( 'tagproof_' . $act );
	}

	/**
	 * Back to the page, with a message for this user only.
	 *
	 * @param string $text Message, or empty.
	 * @param string $type success or error.
	 */
	private static function back( string $text = '', string $type = 'error' ): void {
		if ( '' !== $text ) {
			set_transient( 'tagproof_notice_' . get_current_user_id(), array( $type, $text ), 60 );
		}
		wp_safe_redirect( self::url() );
		exit;
	}

	public static function handle_save(): void {
		self::guard( 'save' );
		// phpcs:disable WordPress.Security.NonceVerification.Missing -- checked in guard().
		$server = isset( $_POST['server'] ) ? trim( sanitize_text_field( wp_unslash( $_POST['server'] ) ) ) : '';
		$token  = isset( $_POST['token'] ) ? trim( sanitize_text_field( wp_unslash( $_POST['token'] ) ) ) : '';
		// phpcs:enable
		$server = untrailingslashit( esc_url_raw( $server, array( 'http', 'https' ) ) );
		if ( '' === $server || ! wp_parse_url( $server, PHP_URL_HOST ) ) {
			self::back( __( 'Type the full address of your TagProof server, for example https://tagproof.example.com.', 'tagproof' ) );
		}
		$old     = TagProof_Client::settings();
		$changes = array( 'server' => $server );
		if ( '' !== $token ) {
			$changes['token'] = $token;
		} elseif ( $server !== $old['server'] ) {
			$changes['token'] = ''; // Never send the old server's token to a new address.
		}
		if ( $server !== $old['server'] ) {
			$changes += array(
				'audit'   => 0,
				'project' => 0,
				'deploy'  => '',
			);
		}
		TagProof_Client::save( $changes );
		if ( ! TagProof_Client::ready() ) {
			self::back( __( 'Type the access token of the server too.', 'tagproof' ) );
		}
		$ok = TagProof_Client::api( 'GET', '/api/audits?limit=1' );
		if ( is_wp_error( $ok ) ) {
			self::back( $ok->get_error_message() );
		}
		self::back( __( 'Connected.', 'tagproof' ), 'success' );
	}

	public static function handle_audit(): void {
		self::guard( 'audit' );
		$a = TagProof_Client::api( 'POST', '/api/audits', array( 'url' => home_url( '/' ) ) );
		if ( is_wp_error( $a ) ) {
			self::back( $a->get_error_message() );
		}
		TagProof_Client::save( array( 'audit' => (int) $a['id'] ) );
		self::back();
	}

	public static function handle_monitor(): void {
		self::guard( 'monitor' );
		$id = (int) TagProof_Client::settings()['audit'];
		// Later checks are compared with the report, so somebody has to have read it. The nonce was checked in guard().
		if ( empty( $_POST['approved'] ) ) { // phpcs:ignore WordPress.Security.NonceVerification.Missing
			self::back( __( 'Read the full report first, then tick that you have read it. The daily checks are compared with it.', 'tagproof' ) );
		}
		$p = TagProof_Client::api( 'POST', '/api/audits/' . $id . '/monitor', array( 'approved' => true ) );
		if ( is_wp_error( $p ) ) {
			self::back( $p->get_error_message() );
		}
		// Only the end of the address: the hook is called at the server typed in the settings.
		preg_match( '~/hooks/deploy/[A-Za-z0-9_-]+$~', (string) ( $p['deploy_url'] ?? '' ), $m );
		TagProof_Client::save(
			array(
				'project' => (int) $p['id'],
				'deploy'  => $m[0] ?? '',
			)
		);
		self::back( __( 'The shop is now checked every day, and after each plugin or theme change.', 'tagproof' ), 'success' );
	}

	public static function handle_stop(): void {
		self::guard( 'stop' );
		wp_clear_scheduled_hook( TagProof_Changes::EVENT );
		TagProof_Client::save(
			array(
				'project' => 0,
				'deploy'  => '',
			)
		);
		self::back( __( 'Changes on this site no longer start a check. The daily check goes on until you delete the project on the server.', 'tagproof' ), 'success' );
	}

	private static function form( string $act, string $label, string $css = 'button button-primary' ): void {
		echo '<form method="post" action="' . esc_url( admin_url( 'admin-post.php' ) ) . '" style="display:inline-block;margin:0 8px 0 0">';
		echo '<input type="hidden" name="action" value="' . esc_attr( 'tagproof_' . $act ) . '">';
		wp_nonce_field( 'tagproof_' . $act );
		if ( 'monitor' === $act ) {
			echo '<label style="display:block;margin:0 0 8px"><input type="checkbox" name="approved" value="1" required> ' . esc_html__( 'I have read the full report. Compare later checks with it.', 'tagproof' ) . '</label>';
		}
		echo '<button class="' . esc_attr( $css ) . '">' . esc_html( $label ) . '</button></form>';
	}

	public static function page(): void {
		$s = TagProof_Client::settings();
		echo '<div class="wrap"><h1>TagProof</h1>';
		$notice = get_transient( 'tagproof_notice_' . get_current_user_id() );
		if ( is_array( $notice ) ) {
			delete_transient( 'tagproof_notice_' . get_current_user_id() );
			echo '<div class="notice notice-' . ( 'success' === $notice[0] ? 'success' : 'error' ) . '"><p>' . esc_html( $notice[1] ) . '</p></div>';
		}
		if ( TagProof_Client::ready() ) {
			self::daily( $s );
			self::audit( $s );
		} else {
			echo '<p style="max-width:70ch">' . esc_html__( 'TagProof opens your shop like a visitor, uses the cookie banner, goes as far as the checkout without ordering, and tells you what is wrong with the tracking. The check runs on a TagProof server: yours, or the one of your agency.', 'tagproof' ) . '</p>';
		}
		self::connection( $s );
		echo '</div>';
	}

	/**
	 * The daily check, once it is on.
	 *
	 * @param array $s Settings.
	 */
	private static function daily( array $s ): void {
		if ( ! $s['project'] ) {
			return;
		}
		echo '<h2>' . esc_html__( 'Daily check', 'tagproof' ) . '</h2>';
		$p = TagProof_Client::api( 'GET', '/api/projects/' . (int) $s['project'] );
		if ( is_wp_error( $p ) ) {
			if ( 'tagproof_missing' === $p->get_error_code() ) {
				echo '<p>' . esc_html__( 'The project was deleted on the server.', 'tagproof' ) . '</p>';
				self::form( 'stop', __( 'Remove it here too', 'tagproof' ), 'button' );
			} else {
				echo '<p>' . esc_html( $p->get_error_message() ) . '</p>';
			}
			return;
		}
		$scan   = is_array( $p['latest_scan'] ?? null ) ? $p['latest_scan'] : array();
		$errors = (int) ( $scan['errors'] ?? 0 );
		switch ( $scan['status'] ?? '' ) {
			case 'passed':
				$text = __( 'The last check found no problem.', 'tagproof' );
				break;
			case 'failed':
				/* translators: %d: number of problems */
				$text = sprintf( _n( 'The last check found %d problem.', 'The last check found %d problems.', $errors, 'tagproof' ), $errors );
				break;
			case 'incomplete':
				$text = __( 'The last check could not get to the end of the shop, so it was not fully checked.', 'tagproof' );
				break;
			case 'error':
				$text = __( 'The last check could not run.', 'tagproof' );
				break;
			default:
				$text = __( 'A check is waiting or running.', 'tagproof' );
		}
		echo '<p><strong>' . esc_html( $text ) . '</strong> <a href="' . esc_url( $s['server'] . '/projects/' . (int) $s['project'] ) . '" target="_blank" rel="noopener">' . esc_html__( 'Open the results', 'tagproof' ) . '</a></p>';
		if ( $s['deploy'] ) {
			echo '<p>' . esc_html__( 'It also runs five minutes after a plugin, theme or WordPress update.', 'tagproof' ) . '</p>';
		}
		self::form( 'stop', __( 'Stop checking after changes', 'tagproof' ), 'button' );
	}

	/**
	 * The audit: start, progress, result.
	 *
	 * @param array $s Settings.
	 */
	private static function audit( array $s ): void {
		echo '<h2>' . esc_html__( 'Check this shop', 'tagproof' ) . '</h2>';
		$a = $s['audit'] ? TagProof_Client::api( 'GET', '/api/audits/' . (int) $s['audit'] ) : null;
		if ( is_wp_error( $a ) && 'tagproof_missing' !== $a->get_error_code() ) {
			echo '<p>' . esc_html( $a->get_error_message() ) . '</p>';
			return;
		}
		if ( ! is_array( $a ) ) {
			echo '<p style="max-width:70ch">' . esc_html__( 'A real browser visits your shop from outside. No order is placed and no form is sent. It takes one to two minutes.', 'tagproof' ) . '</p>';
			self::form( 'audit', __( 'Check my shop', 'tagproof' ) );
			return;
		}
		if ( in_array( $a['status'], array( 'queued', 'running' ), true ) ) {
			echo '<p role="status"><strong>' . esc_html( ! empty( $a['stage'] ) ? $a['stage'] : __( 'Waiting to start', 'tagproof' ) ) . '</strong></p>';
			echo '<progress max="100" value="' . esc_attr( (string) (int) $a['progress'] ) . '" style="width:320px;max-width:100%"></progress>';
			echo '<p>' . esc_html__( 'This page updates by itself. You can leave it and come back.', 'tagproof' ) . '</p>';
			wp_print_inline_script_tag( 'setTimeout(function () { location.reload(); }, 4000);' );
			return;
		}
		if ( 'done' !== $a['status'] ) {
			echo '<p><strong>' . esc_html__( 'The check could not finish.', 'tagproof' ) . '</strong> ' . esc_html( $a['message'] ?? '' ) . '</p>';
			self::form( 'audit', __( 'Try again', 'tagproof' ) );
			return;
		}

		$errors   = (int) $a['errors'];
		$warnings = (int) $a['warnings'];
		/* translators: 1: problems, 2: possible improvements */
		$verdict = $errors || $warnings ? sprintf( __( '%1$d to fix, %2$d to improve', 'tagproof' ), $errors, $warnings ) : __( 'No problem found', 'tagproof' );
		echo '<p style="font-size:16px"><strong>' . esc_html( $verdict ) . '</strong></p>';
		if ( ! empty( $a['findings'] ) && is_array( $a['findings'] ) ) {
			echo '<table class="widefat striped" style="max-width:960px"><thead><tr><th style="width:80px"></th><th>' . esc_html__( 'What is wrong', 'tagproof' ) . '</th><th>' . esc_html__( 'How to fix it', 'tagproof' ) . '</th></tr></thead><tbody>';
			foreach ( $a['findings'] as $f ) {
				echo '<tr><td>' . esc_html( 'error' === ( $f['severity'] ?? '' ) ? __( 'Fix', 'tagproof' ) : ( 'check' === ( $f['certainty'] ?? '' ) ? __( 'Check', 'tagproof' ) : __( 'Improve', 'tagproof' ) ) ) . '</td>';
				echo '<td><strong>' . esc_html( $f['title'] ?? '' ) . '</strong><br>' . esc_html( $f['impact'] ?? '' ) . '</td><td>' . esc_html( 'check' === ( $f['certainty'] ?? '' ) && ! empty( $f['verify'] ) ? $f['verify'] . ' ' . ( $f['fix'] ?? '' ) : ( $f['fix'] ?? '' ) ) . '</td></tr>';
			}
			echo '</tbody></table>';
		}
		echo '<div style="margin-top:16px">';
		echo '<a class="button" style="margin-right:8px" target="_blank" rel="noopener" href="' . esc_url( $s['server'] . '/audits/' . (int) $a['id'] ) . '">' . esc_html__( 'Full report', 'tagproof' ) . '</a>';
		if ( ! $s['project'] && ! empty( $a['can_monitor'] ) ) {
			self::form( 'monitor', __( 'Check every day and after changes', 'tagproof' ) );
		}
		self::form( 'audit', __( 'Check again', 'tagproof' ), 'button' );
		echo '</div>';
	}

	/**
	 * Address and token of the server.
	 *
	 * @param array $s Settings.
	 */
	private static function connection( array $s ): void {
		$fixed = defined( 'TAGPROOF_TOKEN' );
		echo '<h2>' . esc_html__( 'Connection', 'tagproof' ) . '</h2>';
		echo '<form method="post" action="' . esc_url( admin_url( 'admin-post.php' ) ) . '"><input type="hidden" name="action" value="tagproof_save">';
		wp_nonce_field( 'tagproof_save' );
		echo '<table class="form-table" role="presentation"><tr><th scope="row"><label for="tagproof-server">' . esc_html__( 'Server address', 'tagproof' ) . '</label></th>';
		echo '<td><input class="regular-text" id="tagproof-server" name="server" type="url" required placeholder="https://tagproof.example.com" value="' . esc_attr( $s['server'] ) . '"></td></tr>';
		echo '<tr><th scope="row"><label for="tagproof-token">' . esc_html__( 'Access token', 'tagproof' ) . '</label></th><td>';
		if ( $fixed ) {
			echo '<p>' . esc_html__( 'Set by TAGPROOF_TOKEN in wp-config.php.', 'tagproof' ) . '</p>';
		} else {
			$hint = '' !== $s['token'] ? __( 'Saved. Leave empty to keep it.', 'tagproof' ) : '';
			echo '<input class="regular-text" id="tagproof-token" name="token" type="password" autocomplete="off" placeholder="' . esc_attr( $hint ) . '">';
			echo '<p class="description">' . esc_html__( 'The TAGPROOF_API_TOKEN of the server. It gives full access to it, so connect only to a server you run or trust.', 'tagproof' ) . '</p>';
		}
		echo '</td></tr></table><p><button class="button' . ( TagProof_Client::ready() ? '' : ' button-primary' ) . '">' . esc_html__( 'Save', 'tagproof' ) . '</button></p></form>';
	}
}
