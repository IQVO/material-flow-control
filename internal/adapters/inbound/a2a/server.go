// Package a2a is material-flow-control's inbound Agent2Agent adapter: a third driving adapter over the
// SAME read queries the REST and MCP adapters serve, through the usecases.Reader (ADR 0007), built on the
// official A2A Go SDK (a2aproject/a2a-go/v2), JSON-RPC 2.0 over HTTP, with the Agent Card at the
// well-known path.
//
// A2A is the DELEGATION channel between agents: a client sends a goal-shaped skill request and this agent
// answers from its own state through its own read queries. It is not a data-sync channel: facts still
// travel only as CloudEvents on Kafka through the outbox. The agent is READ-ONLY like the MCP server: its
// two skills read, through a required `view` argument (ADR 0012), a transport's status or a container's
// position (track_movement) and a station queue, the subsystem capacity or the AS/RS unit states
// (capacity_and_queues). Requesting, cancelling and resolving a clarification stay on REST. No
// outbound A2A client lives here, and no auth of any kind (fleet decision 2026-09-11). Equipment ids
// (robot keys, storage job and leg ids) appear here and in the MCP view only, never on relationship 1.
package a2a

import (
	"context"
	"iter"
	"net/http"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/capacity"
	"github.com/IQVO/material-flow-control/internal/domain/stationqueue"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
)

// Config is the deployment identity of the agent: the absolute URL clients dial (advertised on the card;
// in-cluster http://<release>-a2a.<ns>.svc.cluster.local:8093/) and the card version.
type Config struct {
	AgentURL string
	Version  string
}

// Reads is the read side the skills need, the same method set as the MCP adapter's (*usecases.Reader
// implements it). Nothing here can write (ADR 0007); cmd/a2a wires no write seam.
type Reads interface {
	Transport(ctx context.Context, requestID string) (usecases.TransportView, error)
	OrderDetail(ctx context.Context, requestID string) (transportorder.Snapshot, error)
	Track(ctx context.Context, containerID string) (usecases.TrackView, error)
	Station(ctx context.Context, stationID string) (stationqueue.Snapshot, error)
	Subsystems(ctx context.Context) ([]capacity.Snapshot, error)
	EquipmentUnits(ctx context.Context, asrsID string) ([]facts.EquipmentState, error)
}

// Deps is everything the skills need, injected by the composition root.
type Deps struct {
	Reads Reads
}

// cardDescription is what an agent client is told about this agent.
const cardDescription = "material-flow-control (read-only): track a movement (transport status, container position) and read capacity and " +
	"queues (station queues, subsystem capacity, AS/RS unit states) of the WCS material flow controller. Authority L1: it reads, it never moves a container."

// Card is the Agent Card: two curated, goal-shaped READ skills (ADR 0012), each tagged authority:L1 (Agentic
// Standard v2) and each reading what MCP tools already read. No security schemes on purpose: unauthenticated by the same fleet
// decision as REST and MCP.
func Card(cfg Config) *a2a.AgentCard {
	return &a2a.AgentCard{
		Name:                "material-flow-control",
		Description:         cardDescription,
		Version:             cfg.Version,
		Provider:            &a2a.AgentProvider{Org: "IQVO", URL: "https://github.com/IQVO/material-flow-control"},
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(cfg.AgentURL, a2a.TransportProtocolJSONRPC)},
		DefaultInputModes:   []string{contentTypeJSON, "text/plain"},
		DefaultOutputModes:  []string{contentTypeJSON, "text/plain"},
		Capabilities:        a2a.AgentCapabilities{Streaming: false},
		Skills: []a2a.AgentSkill{
			{
				ID:   skillTrackMovement,
				Name: "Track a movement",
				Description: "Answer where a movement is. Arguments: view (required, one of transport, container). View transport " +
					"(transportRequestId required) answers one transport request: status (IN_PROGRESS, CANCEL_REQUESTED, COMPLETED, " +
					"FAILED, REJECTED), reason, the container's last confirmed location and every leg with its subsystem, kind " +
					"(RETRIEVE, MOVE, STORE), status, the subsystem's job or leg id and the robot; it answers a " +
					"transport-request-not-found problem for an unknown id and a transport-request-expired problem for an id whose " +
					"ended order the retention purged. View container (containerId required) answers where a container physically " +
					"is (IN_ASRS, AT_PORT, ON_ROBOT with the robot, AT_STATION, AT_HANDOFF, AT_CLARIFICATION, UNKNOWN), its active " +
					"transport and its clarification reason; it answers a container-track-not-found problem for an unknown " +
					"container. Another view's id argument, an unknown argument or an unknown view is an invalid-argument problem. " +
					"Persists nothing.",
				Tags:       []string{"transport", "container", "read", "authority:L1"},
				InputModes: []string{contentTypeJSON},
				Examples: []string{
					`{"skill":"track_movement","arguments":{"view":"transport","transportRequestId":"task-1.1"}}`,
					`{"skill":"track_movement","arguments":{"view":"container","containerId":"TOTE-1"}}`,
				},
			},
			{
				ID:   skillCapacityAndQueues,
				Name: "Capacity and queues",
				Description: "Answer how loaded the material flow is. Arguments: view (required, one of station_queue, " +
					"subsystem_capacity, asrs_units). View station_queue (stationId required) answers a goods-to-person station " +
					"queue: buffer limit, the containers occupying it in position order and the containers waiting upstream in " +
					"admission order (priority, then due time); it answers a station-not-found problem for an unknown station. View " +
					"subsystem_capacity (no other argument) answers the capacity of the AMR fleet, the AS/RS and every station as " +
					"SubsystemCapacityChanged publishes it (status, units total and available, open work, capacity per hour, queue " +
					"depth). View asrs_units (asrsId required) answers the last reported state of every shuttle-and-lift unit of one " +
					"AS/RS (IDLE, EXECUTE, HELD), as asrs-control's EquipmentStateChanged reported it; it answers an asrs-not-found " +
					"problem for an AS/RS the layout does not name. Another view's id argument, an unknown argument or an unknown " +
					"view is an invalid-argument problem. Persists nothing.",
				Tags:       []string{"capacity", "station", "asrs", "read", "authority:L1"},
				InputModes: []string{contentTypeJSON},
				Examples: []string{
					`{"skill":"capacity_and_queues","arguments":{"view":"station_queue","stationId":"ST1"}}`,
					`{"skill":"capacity_and_queues","arguments":{"view":"subsystem_capacity"}}`,
					`{"skill":"capacity_and_queues","arguments":{"view":"asrs_units","asrsId":"ASRS1"}}`,
				},
			},
		},
	}
}

// NewExecutor maps an incoming message to a skill and answers with ONE agent Message (a message-only
// agent): every skill is a request/response read, so there is no Task lifecycle. The answer carries the
// caller's contextId so a delegating saga can group it, and no taskId (carry, Task 21 review: no Task exists).
func NewExecutor(deps Deps) a2asrv.AgentExecutor {
	return a2asrv.AgentExecutorFunc(func(ctx context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			yield(answer(ctx, deps, ec), nil)
		}
	})
}

// Handler wraps the executor in the JSON-RPC 2.0 HTTP handler, the only transport shipped.
func Handler(executor a2asrv.AgentExecutor) http.Handler {
	return a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor))
}
