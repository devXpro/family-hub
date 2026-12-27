# frozen_string_literal: true

# The module's side of the request channel in Ruby (docs/CONTRACT.md, "Module requests").
#
# A module that declares requests: true never calls the hub. The hub keeps a long poll open to the module's
# GET /hub/v1/requests?wait_s=<s> and posts each result to POST /hub/v1/requests/{id}/result, both with the hub's
# identity of scope "requests" (check it with verify.rb's Verifier#verify(..., "requests")). FamilyHub::Requests is a
# queue in memory that answers both endpoints and gives the module do_request(op, args), which waits for the result.
# Wire it into your framework (Rack here):
#
#   rq = FamilyHub::Requests.new
#   # GET /hub/v1/requests, after verify(..., "requests"): 200, application/json
#   [200, { "content-type" => "application/json" }, [JSON.generate(rq.poll(Integer(params["wait_s"] || 0)))]]
#   # POST /hub/v1/requests/{id}/result, after verify(..., "requests"): always 204
#   rq.result(id, JSON.parse(body)); [204, {}, []]
#   # anywhere in the module (another thread than the poll's):
#   status, error, result = rq.do_request("live.create", { "account" => acc, "person" => sub, "ttl_s" => 900 })
#
# Self-test, no gems needed (stdlib only), against the vector next to this file:
#
#   ruby requests.rb requests-vector.json

require "json"
require "monitor"
require "securerandom"

module FamilyHub
  MAX_WAIT = 25
  MAX_BATCH = 16
  MAX_ARGS = 64 << 10
  REQUEST_ID = /\Ar-[0-9a-f]{16}\z/

  # No result came in time: the hub did not poll, or its result was lost. The op may or may not have run.
  class Unavailable < StandardError; end

  class Requests
    def initialize(timeout: 60, resend_after: 15, now: -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) })
      @timeout = timeout
      @resend_after = resend_after
      @now = now
      @lock = Monitor.new
      @cond = @lock.new_cond
      @pending = [] # oldest first: { req:, sent:, result: }
    end

    # Asks the hub for op and waits for its result: [status, error, result]. Raises Unavailable after the timeout. A
    # refusal is a result too: check that status is 2xx.
    def do_request(op, args = nil)
      req = { "id" => "r-#{SecureRandom.hex(8)}", "op" => op }
      unless args.nil?
        raise ArgumentError, "the args are longer than #{MAX_ARGS} bytes" if JSON.generate(args).bytesize > MAX_ARGS

        req["args"] = args
      end
      entry = { req: req, sent: nil, result: nil }
      deadline = @now.call + @timeout
      @lock.synchronize do
        @pending << entry
        @cond.broadcast
        while entry[:result].nil?
          left = deadline - @now.call
          if left <= 0
            @pending.delete(entry)
            raise Unavailable, "no result in time"
          end
          @cond.wait([left, 1.0].min)
        end
        r = entry[:result]
        return [r["status"], r["error"].to_s, r["result"]]
      end
    end

    # The answer of GET /hub/v1/requests: what is due at once, else after at most wait_s seconds an empty list. A
    # request handed out without a result is handed out again after resend_after seconds.
    def poll(wait_s)
      wait_s = wait_s.to_i.clamp(0, MAX_WAIT)
      deadline = @now.call + wait_s
      @lock.synchronize do
        loop do
          due = take_due
          left = deadline - @now.call
          return { "requests" => due } if !due.empty? || left <= 0

          @cond.wait([left, 1.0].min)
        end
      end
    end

    # Takes the result of POST /hub/v1/requests/{id}/result; an id it does not know changes nothing.
    def result(request_id, body)
      @lock.synchronize do
        entry = @pending.find { |e| e[:req]["id"] == request_id }
        return if entry.nil?

        entry[:result] = body
        @pending.delete(entry)
        @cond.broadcast
      end
    end

    def pending
      @lock.synchronize { @pending.size }
    end

    private

    def take_due
      now = @now.call
      out = []
      @pending.each do |e|
        break if out.size == MAX_BATCH

        if e[:sent].nil? || now - e[:sent] >= @resend_after
          e[:sent] = now
          out << e[:req]
        end
      end
      out
    end
  end

  def self.selftest(path)
    v = JSON.parse(File.read(path))
    v["ids"]["valid"].each { |id| raise "#{id} refused" unless REQUEST_ID.match?(id) }
    v["ids"]["invalid"].each { |id| raise "#{id} taken" if REQUEST_ID.match?(id) }

    clock = [1000.0]
    rq = Requests.new(timeout: 5, resend_after: 10, now: -> { clock[0] })
    raise "not empty" unless rq.poll(0) == { "requests" => [] }

    done = nil
    t = Thread.new { done = rq.do_request(v["request"]["op"], v["request"]["args"]) }
    sleep 0.01 while rq.pending.zero?
    got = rq.poll(0)["requests"]
    raise "one request: #{got}" unless got.size == 1 && REQUEST_ID.match?(got[0]["id"])
    raise "op and args: #{got}" unless got[0]["op"] == v["request"]["op"] && got[0]["args"] == v["request"]["args"]
    raise "handed out twice" unless rq.poll(0) == { "requests" => [] }

    clock[0] += 11
    raise "not again" unless rq.poll(0)["requests"][0]["id"] == got[0]["id"]

    rq.result("r-ffffffffffffffff", { "status" => 204 })
    rq.result(got[0]["id"], v["created"])
    t.join(5)
    raise "the result: #{done}" unless done == [201, "", v["created"]["result"]]

    refused = nil
    t = Thread.new { refused = rq.do_request("nope.op") }
    sleep 0.01 while rq.pending.zero?
    req = rq.poll(0)["requests"][0]
    raise "args with none: #{req}" if req.key?("args")

    rq.result(req["id"], v["unknown_op"])
    t.join(5)
    raise "the refusal: #{refused}" unless refused == [400, "unknown_op", nil]

    many = Array.new(MAX_BATCH + 2) do
      Thread.new do
        rq.do_request("live.delete", { "session" => "l-0123456789abcdef" })
      rescue Unavailable
        nil
      end
    end
    sleep 0.01 while rq.pending < MAX_BATCH + 2
    raise "a full batch" unless rq.poll(0)["requests"].size == MAX_BATCH
    raise "the rest" unless rq.poll(0)["requests"].size == 2

    clock[0] += 6 # past the timeout: every request gives up
    many.each { |th| th.join(5) }
    raise "still pending" unless rq.pending.zero?

    puts "ok: the request channel behaves as the contract says"
  end
end

FamilyHub.selftest(ARGV[0] || File.join(__dir__, "requests-vector.json")) if $PROGRAM_NAME == __FILE__
