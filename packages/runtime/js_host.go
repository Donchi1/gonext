package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/dop251/goja"
	"gonext/packages/durable"
)

// ExecuteJSBundle runs a bundled "use gonext" JavaScript file inside an isolated Goja VM.
// It injects native Go bindings for `@gonext/core` so JS code gets crash-proof step.run and step.sleep.
func ExecuteJSBundle(bundlePath string, reqPayload map[string]any, wCtx *durable.WorkflowContext) (any, error) {
	code, err := os.ReadFile(bundlePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read JS bundle %s: %w", bundlePath, err)
	}

	vm := goja.New()

	// Set up CommonJS `module.exports` so esbuild output exports POST/GET handlers cleanly.
	moduleObj := vm.NewObject()
	exportsObj := vm.NewObject()
	_ = moduleObj.Set("exports", exportsObj)
	_ = vm.Set("module", moduleObj)
	_ = vm.Set("exports", exportsObj)

	// Mark global environment so `@gonext/core` knows it is running inside the native Go host.
	_ = vm.Set("__GONEXT_NATIVE__", true)

	// Build the `step` object backed by our Go + Redis durable engine.
	stepObj := vm.NewObject()

	// Bind `step.run(stepId, fn)`
	_ = stepObj.Set("run", func(call goja.FunctionCall) goja.Value {
		stepID := call.Argument(0).String()
		fn, ok := goja.AssertFunction(call.Argument(1))
		if !ok {
			panic(vm.NewTypeError("step.run second argument must be a function"))
		}

		res, runErr := durable.Run(wCtx, stepID, 3, func() (any, error) {
			val, err := fn(goja.Undefined())
			if err != nil {
				return nil, err
			}
			return val.Export(), nil
		})
		if runErr != nil {
			panic(vm.ToValue(runErr.Error()))
		}
		return vm.ToValue(res)
	})

	// Bind `step.sleep(stepId, seconds)`
	_ = stepObj.Set("sleep", func(call goja.FunctionCall) goja.Value {
		stepID := call.Argument(0).String()
		seconds := call.Argument(1).ToInteger()

		if sleepErr := wCtx.Sleep(stepID, time.Duration(seconds)*time.Second); sleepErr != nil {
			panic(vm.ToValue(sleepErr.Error()))
		}
		return goja.Undefined()
	})

	_ = vm.Set("__GONEXT_STEP__", stepObj)

	// Expose `require("@gonext/core")` inside the JS sandbox.
	_ = vm.Set("require", func(call goja.FunctionCall) goja.Value {
		modName := call.Argument(0).String()
		if modName == "@gonext/core" {
			coreMod := vm.NewObject()
			_ = coreMod.Set("step", stepObj)
			return coreMod
		}
		panic(vm.NewTypeError("cannot find module: " + modName))
	})

	// Evaluate the compiled JavaScript bundle.
	if _, err := vm.RunString(string(code)); err != nil {
		return nil, fmt.Errorf("JS runtime error: %w", err)
	}

	// Look up the exported `POST` handler function.
	exported := moduleObj.Get("exports").ToObject(vm)
	handler, ok := goja.AssertFunction(exported.Get("POST"))
	if !ok {
		return nil, fmt.Errorf("route %s must export a POST function", bundlePath)
	}

	// Pass serialized JSON request body into the JS handler.
	reqJSON, _ := json.Marshal(reqPayload)
	reqObj := vm.NewObject()
	_ = reqObj.Set("body", string(reqJSON))

	output, err := handler(goja.Undefined(), reqObj)
	if err != nil {
		return nil, err
	}

	return output.Export(), nil
}
