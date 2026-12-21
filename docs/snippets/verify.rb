# frozen_string_literal: true

# Verify the Family Hub identity headers in a Ruby module (docs/CONTRACT.md, "Identity" and "App API").
#
# Self-test against the Go-signed test vectors next to this file, with gems in a throwaway directory:
#
#   gem install --no-document --install-dir /tmp/fh-verify-gems jwt jwt-eddsa   # jwt 3.x; jwt-eddsa brings ed25519
#   GEM_HOME=/tmp/fh-verify-gems GEM_PATH=/tmp/fh-verify-gems ruby verify.rb vector.json
#
# In a module: build one Verifier at start with Verifier.from_env and call verify on every request except the
# health check and the public sub-path, with the X-Hub-Identity header, the request's method, its raw target (path
# and query exactly as on the request line, e.g. Rack's REQUEST_URI), its raw body and the scope of the endpoint
# ("mcp", "status", "setup", "delete", "app", "outbox", "requests" or "live"). Below <http.api>/public/ call
# verify_public with the X-Hub-Public header instead: that token names nobody, so authorize such a request by what
# it carries (e.g. a capability).
# Answer IdentityError with 401 and an empty body. Take the account only from claims["acc"], and the native app of
# scope "app" from claims["app"]. Never authorize on the Mcp-Method, Mcp-Name or Mcp-Param-* headers: the identity
# covers the body, not them.

require "base64"
require "digest"
require "json"
require "jwt"
require "jwt/eddsa" # EdDSA for jwt 3.x, on top of the ed25519 gem
require "tmpdir"

module FamilyHub
  TTL = 60
  SKEW = 5
  REPLAY_WINDOW = 120
  MAX_TOKEN = 8 << 10
  STRING_CLAIMS = %w[iss aud sub acc name role clt scp app jti htm htu bh].freeze

  # The request carries no valid identity. The message is for logs at DEBUG only, never for the answer.
  class IdentityError < StandardError; end

  def self.body_hash(body)
    Base64.urlsafe_encode64(Digest::SHA256.digest(body), padding: false)
  end

  # Checks hub-signed identity tokens. Thread-safe; the replay cache lives in this process.
  class Verifier
    def self.from_env
      new(ENV.fetch("HUB_JWKS_FILE"), ENV.fetch("HUB_ISSUER"), ENV.fetch("HUB_MODULE_ID"))
    end

    def initialize(jwks_file, issuer, module_id, now: -> { Time.now.to_i })
      @jwks_file = jwks_file
      @issuer = issuer
      @module_id = module_id
      @now = now
      @lock = Mutex.new
      @keys = {}
      @stamp = nil
      @loaded_at = 0
      @seen = {}
      @lock.synchronize { reload(force: true) }
    end

    # Checks X-Hub-Identity for an endpoint of scope. The claims name the person (sub), the family (acc) and, for
    # scope "app", the native app (app). A token of scope "outbox" or "requests" is the hub's own and names nobody.
    def verify(token, method, target, body, scope)
      raise IdentityError, "the public scope is only accepted in X-Hub-Public" if scope.to_s.empty? || scope == "public"

      verify_token(token, method, target, body) { |c| check_identity(c, scope) }
    end

    # Checks X-Hub-Public on the public sub-path of the app API: a token of the hub (clt hub, scp public) for this
    # very request, naming no person, family or app.
    def verify_public(token, method, target, body)
      verify_token(token, method, target, body) { |c| check_public(c) }
    end

    private

    def verify_token(token, method, target, body)
      raise IdentityError, "no identity header" if token.nil? || token.empty? || token.bytesize > MAX_TOKEN

      claims, header = decode(token)
      raise IdentityError, "bad header" unless header["typ"].nil? || header["typ"] == "JWT"
      raise IdentityError, "crit is not supported" if header.key?("crit")

      check_claims(claims, method, target, body)
      yield claims
      remember(claims["jti"])
      claims
    end

    def decode(token)
      JWT.decode(token, nil, true,
                 algorithm: "EdDSA", iss: @issuer, verify_iss: true, aud: @module_id, verify_aud: true,
                 verify_expiration: false, verify_not_before: false, verify_iat: false,
                 required_claims: %w[iss aud iat exp jti]) do |header|
        raise IdentityError, "alg is not EdDSA" unless header["alg"] == "EdDSA"

        key(header["kid"])
      end
    rescue JWT::DecodeError => e
      raise IdentityError, e.message
    end

    def check_claims(c, method, target, body)
      raise IdentityError, "aud must be one string, the module id" unless c["aud"].is_a?(String) # jwt would accept a list
      raise IdentityError, "a claim that must be a string is not" if STRING_CLAIMS.any? { |k| c.key?(k) && !c[k].is_a?(String) }

      now = @now.call
      iat = c["iat"]
      exp = c["exp"]
      raise IdentityError, "exp - iat is not 0-60 s" unless iat.is_a?(Integer) && exp.is_a?(Integer) && (0..TTL).cover?(exp - iat)
      raise IdentityError, "expired or not yet valid" if now < iat - SKEW || now > exp + SKEW
      raise IdentityError, "bad jti" if c["jti"].empty? || c["jti"].length > 128
      raise IdentityError, "htm or htu does not match the request" if c["htm"] != method || c["htu"] != target
      raise IdentityError, "bh does not match the body" if c["bh"] != FamilyHub.body_hash(body)
    end

    def check_identity(c, scope)
      raise IdentityError, "scope does not fit the endpoint" if c["scp"] != scope

      if %w[outbox requests].include?(scope)
        # The outbox and the request channel are about the module as a whole: the hub's token names nobody.
        raise IdentityError, "clt does not fit the scope" unless c["clt"] == "hub"
        raise IdentityError, "this token names no account, person or app" unless %w[acc sub name role app].all? { |k| c[k].to_s.empty? }

        return
      end

      raise IdentityError, "no acc or sub" if c["acc"].to_s.empty? || c["sub"].to_s.empty?
      raise IdentityError, "clt does not fit the scope" if (c["scp"] == "app") != (c["clt"] == "app")
      raise IdentityError, "app is set without clt app, or missing with it" if (c["clt"] == "app") == c["app"].to_s.empty?
    end

    def check_public(c)
      raise IdentityError, "not a public token of the hub" unless c["scp"] == "public" && c["clt"] == "hub"
      raise IdentityError, "a public token names no person, account or app" unless [c["sub"], c["acc"], c["app"]].all? { |x| x.to_s.empty? }
    end

    def remember(jti)
      now = @now.call
      @lock.synchronize do
        @seen.delete_if { |_, t| now - t > REPLAY_WINDOW }
        raise IdentityError, "replayed jti" if @seen.key?(jti)

        @seen[jti] = now
      end
    end

    def key(kid)
      @lock.synchronize do
        safe_reload(force: false)
        safe_reload(force: true) if !@keys.key?(kid) && @now.call - @loaded_at >= 1
        @keys.fetch(kid) { raise IdentityError, "unknown kid" }
      end
    end

    # Keeps the last good keys while the file is being replaced.
    def safe_reload(force:)
      reload(force: force)
    rescue SystemCallError, JSON::ParserError, IdentityError
      nil
    end

    def reload(force:)
      st = File.stat(@jwks_file)
      stamp = [st.mtime.to_r, st.size]
      return if !force && stamp == @stamp

      keys = {}
      JSON.parse(File.read(@jwks_file)).fetch("keys", []).each do |k|
        next unless k["kty"] == "OKP" && k["crv"] == "Ed25519" && !k["kid"].to_s.empty?
        next unless [nil, "sig"].include?(k["use"]) && [nil, "EdDSA"].include?(k["alg"])

        x = Base64.urlsafe_decode64(k["x"].to_s)
        keys[k["kid"]] = Ed25519::VerifyKey.new(x) if x.bytesize == 32
      rescue ArgumentError
        next
      end
      raise IdentityError, "jwks: no Ed25519 signing key" if keys.empty?

      @keys = keys
      @stamp = stamp
      @loaded_at = @now.call
    end
  end

  def self.selftest(path)
    v = JSON.parse(File.read(path))
    Dir.mktmpdir do |dir|
      jwks = File.join(dir, "identity.jwks")
      File.write(jwks, JSON.generate(v["jwks"]))
      at = ->(t, module_id = v["module_id"]) { Verifier.new(jwks, v["issuer"], module_id, now: -> { t }) }
      args = [v["token"], v["method"], v["target"], v["body"], v["scope"]]

      verifier = at.call(v["now"])
      claims = verifier.verify(*args)
      raise "wrong account #{claims["acc"]}" unless claims["acc"] == "acc_1"

      expect_refusal("a replay") { verifier.verify(*args) }
      expect_refusal("another body") { at.call(v["now"]).verify(v["token"], v["method"], v["target"], "{}", v["scope"]) }
      expect_refusal("another target") { at.call(v["now"]).verify(v["token"], v["method"], "/mcp", v["body"], v["scope"]) }
      expect_refusal("another scope") { at.call(v["now"]).verify(v["token"], v["method"], v["target"], v["body"], "status") }
      expect_refusal("an expired token") { at.call(v["now"] + 3600).verify(*args) }
      forged = v["token"][0..-7] + (v["token"].end_with?("AAAAAA") ? "BBBBBB" : "AAAAAA")
      expect_refusal("a forged signature") { at.call(v["now"]).verify(forged, *args[1..]) }
      expect_refusal("another audience") { at.call(v["now"], "other").verify(*args) }

      app = v["app"]
      app_claims = at.call(v["now"]).verify(app["token"], app["method"], app["target"], app["body"], app["scope"])
      raise "wrong app #{app_claims["app"]}" unless app_claims["app"] == "desk"

      pub = v["public"]
      pub_claims = at.call(v["now"]).verify_public(pub["token"], pub["method"], pub["target"], pub["body"])
      raise "a public token names someone" unless [pub_claims["sub"], pub_claims["acc"], pub_claims["app"]].all? { |x| x.to_s.empty? }

      box = v["outbox"]
      box_claims = at.call(v["now"]).verify(box["token"], box["method"], box["target"], box["body"], box["scope"])
      raise "an outbox token names someone" unless box_claims["clt"] == "hub" && %w[sub acc name role app].all? { |k| box_claims[k].to_s.empty? }

      req = v["requests"]
      req_claims = at.call(v["now"]).verify(req["token"], req["method"], req["target"], req["body"], req["scope"])
      raise "a requests token names someone" unless req_claims["scp"] == "requests" && %w[sub acc name role app].all? { |k| req_claims[k].to_s.empty? }

      live = v["live"]
      live_claims = at.call(v["now"]).verify(live["token"], live["method"], live["target"], live["body"], live["scope"])
      raise "a live token without its person" unless live_claims["scp"] == "live" && live_claims["acc"] == "acc_1"

      v["refusals"].each do |c|
        case_args = [c["token"], c["method"], c["target"], c["body"]]
        expect_refusal(c["name"]) do
          if c["header"] == "public"
            at.call(v["now"]).verify_public(*case_args)
          else
            at.call(v["now"]).verify(*case_args, c["scope"])
          end
        end
      end
      puts "ok: verified #{JSON.generate(claims.sort.to_h)}"
    end
  end

  def self.expect_refusal(what)
    yield
  rescue IdentityError
    nil
  else
    raise "#{what} was accepted"
  end
end

FamilyHub.selftest(ARGV[0] || File.join(__dir__, "vector.json")) if $PROGRAM_NAME == __FILE__
