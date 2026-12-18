// Package edge connects a small device, such as a microcontroller on a serial line, to a
// dndm host, with no Router, no Container and no typed-bus converters on the device.
//
// A Node is a remote endpoint over a plain stream on one link. The host side is
// unchanged: a Router with a remote endpoint on the other end of the line sees the device
// as any other remote peer. Publish and Subscribe register typed routes; Out.Send never
// waits; In delivers what the host sends.
//
// The goroutines a Node starts: the link reader and the registration renewal timer, plus
// one per route the host registers (a forwarder for each host interest, a time-to-live
// watchdog for each host intent). Run blocks its caller and starts none.
//
// An arm on a TinyGo board, with a state route out and a target and a config route in:
//
//	link := devices.NewBlockingSerial(machine.Serial) // any io.ReadWriter
//	n := edge.New(link, "easyrobot.manipulator")
//	state, _ := edge.Publish[*types.ManipulatorState](n, "easyrobot.manipulator.raw")
//	target, _ := edge.Subscribe[*types.ManipulatorTarget](n, "easyrobot.manipulator.raw.target")
//	config, _ := edge.Subscribe[*types.ManipulatorConfig](n, "easyrobot.manipulator.raw.config")
//	go n.Run(ctx) // returns when ctx ends or the link closes
//
//	tick := time.NewTicker(100 * time.Millisecond)
//	for {
//		select {
//		case m := <-config.C():
//			handleConfig(m.(*types.ManipulatorConfig))
//		case m := <-target.C():
//			handleTarget(m.(*types.ManipulatorTarget))
//		case <-tick.C:
//			if s := updateMotion(); s != nil {
//				_ = state.Send(s) // ErrNoInterest before the host subscribes: drop it, carry on
//			}
//		}
//	}
//
// Not here yet: a Poll that reads the link from the caller's loop with no reader
// goroutine, for boards with 32 KiB of RAM; and a Recv that decodes into a message the
// caller owns.
package edge
