<?php
/**
 * Talks to the TagProof server.
 *
 * @package TagProof
 */

defined( 'ABSPATH' ) || exit;

/**
 * API client and the plugin's stored settings.
 */
class TagProof_Client {

	const OPTION = 'tagproof';

	/**
	 * Stored settings: server, token, audit (id), project (id), deploy (path of the deploy hook).
	 */
	public static function settings(): array {
		$saved = get_option( self::OPTION, array() );
		$all   = array_merge(
			array(
				'server'  => '',
				'token'   => '',
				'audit'   => 0,
				'project' => 0,
				'deploy'  => '',
			),
			is_array( $saved ) ? $saved : array()
		);
		// wp-config.php wins, for people who keep secrets out of the database.
		if ( defined( 'TAGPROOF_TOKEN' ) ) {
			$all['token'] = (string) TAGPROOF_TOKEN;
		}
		return $all;
	}

	/**
	 * Saves some settings and keeps the others.
	 *
	 * @param array $changes New values by name.
	 */
	public static function save( array $changes ): void {
		$saved = get_option( self::OPTION, array() );
		// Not autoloaded: the token is only needed in the admin area.
		update_option( self::OPTION, array_merge( is_array( $saved ) ? $saved : array(), $changes ), false );
	}

	public static function ready(): bool {
		$s = self::settings();
		return '' !== $s['server'] && '' !== $s['token'];
	}

	/**
	 * Calls the API.
	 *
	 * @param string     $method HTTP method.
	 * @param string     $path   Path, starting with /api/.
	 * @param array|null $body   Sent as JSON.
	 * @return array|WP_Error Decoded answer.
	 */
	public static function api( string $method, string $path, ?array $body = null ) {
		$s    = self::settings();
		$args = array(
			'method'      => $method,
			'timeout'     => 15,
			'redirection' => 0, // The token must not follow a redirect to another server.
			'headers'     => array( 'Authorization' => 'Bearer ' . $s['token'] ),
		);
		if ( null !== $body ) {
			$args['body']                    = wp_json_encode( $body );
			$args['headers']['Content-Type'] = 'application/json';
		}
		$res = wp_remote_request( $s['server'] . $path, $args );
		if ( is_wp_error( $res ) ) {
			/* translators: %s: technical reason */
			return new WP_Error( 'tagproof_connect', sprintf( __( 'The TagProof server did not answer: %s', 'tagproof' ), $res->get_error_message() ) );
		}
		$code = (int) wp_remote_retrieve_response_code( $res );
		$data = json_decode( wp_remote_retrieve_body( $res ), true );
		if ( 401 === $code ) {
			return new WP_Error( 'tagproof_token', __( 'The TagProof server refused the access token.', 'tagproof' ) );
		}
		if ( $code < 200 || $code >= 300 || ! is_array( $data ) ) {
			$why = is_array( $data ) && isset( $data['error'] ) && is_string( $data['error'] )
				? $data['error']
				/* translators: %d: HTTP status code */
				: sprintf( __( 'The address does not answer like a TagProof server (HTTP %d).', 'tagproof' ), $code );
			return new WP_Error( 404 === $code ? 'tagproof_missing' : 'tagproof_error', $why );
		}
		return $data;
	}
}
