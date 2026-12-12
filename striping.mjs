var __create = Object.create;
var __defProp = Object.defineProperty;
var __getOwnPropDesc = Object.getOwnPropertyDescriptor;
var __getOwnPropNames = Object.getOwnPropertyNames;
var __getProtoOf = Object.getPrototypeOf;
var __hasOwnProp = Object.prototype.hasOwnProperty;
var __esm = (fn, res, err) => function __init() {
  if (err) throw err[0];
  try {
    return fn && (res = (0, fn[__getOwnPropNames(fn)[0]])(fn = 0)), res;
  } catch (e) {
    throw err = [e], e;
  }
};
var __commonJS = (cb, mod) => function __require() {
  try {
    return mod || (0, cb[__getOwnPropNames(cb)[0]])((mod = { exports: {} }).exports, mod), mod.exports;
  } catch (e) {
    throw mod = 0, e;
  }
};
var __copyProps = (to, from, except, desc) => {
  if (from && typeof from === "object" || typeof from === "function") {
    for (let key of __getOwnPropNames(from))
      if (!__hasOwnProp.call(to, key) && key !== except)
        __defProp(to, key, { get: () => from[key], enumerable: !(desc = __getOwnPropDesc(from, key)) || desc.enumerable });
  }
  return to;
};
var __toESM = (mod, isNodeMode, target) => (target = mod != null ? __create(__getProtoOf(mod)) : {}, __copyProps(
  // If the importer is in node compatibility mode or this is not an ESM
  // file that has been converted to a CommonJS file using a Babel-
  // compatible transform (i.e. "__esModule" has not been set), then set
  // "default" to the CommonJS "module.exports" for node compatibility.
  isNodeMode || !mod || !mod.__esModule ? __defProp(target, "default", { value: mod, enumerable: true }) : target,
  mod
));

// <define:import.meta.env>
var init_define_import_meta_env = __esm({
  "<define:import.meta.env>"() {
  }
});

// ../astro-tractstack/node_modules/.pnpm/react@19.3.1/node_modules/react/cjs/react.production.js
var require_react_production = __commonJS({
  "../astro-tractstack/node_modules/.pnpm/react@19.3.1/node_modules/react/cjs/react.production.js"(exports) {
    "use strict";
    init_define_import_meta_env();
    var REACT_ELEMENT_TYPE = /* @__PURE__ */ Symbol.for("react.transitional.element");
    var REACT_PORTAL_TYPE = /* @__PURE__ */ Symbol.for("react.portal");
    var REACT_FRAGMENT_TYPE = /* @__PURE__ */ Symbol.for("react.fragment");
    var REACT_STRICT_MODE_TYPE = /* @__PURE__ */ Symbol.for("react.strict_mode");
    var REACT_PROFILER_TYPE = /* @__PURE__ */ Symbol.for("react.profiler");
    var REACT_CONSUMER_TYPE = /* @__PURE__ */ Symbol.for("react.consumer");
    var REACT_CONTEXT_TYPE = /* @__PURE__ */ Symbol.for("react.context");
    var REACT_FORWARD_REF_TYPE = /* @__PURE__ */ Symbol.for("react.forward_ref");
    var REACT_SUSPENSE_TYPE = /* @__PURE__ */ Symbol.for("react.suspense");
    var REACT_MEMO_TYPE = /* @__PURE__ */ Symbol.for("react.memo");
    var REACT_LAZY_TYPE = /* @__PURE__ */ Symbol.for("react.lazy");
    var REACT_ACTIVITY_TYPE = /* @__PURE__ */ Symbol.for("react.activity");
    var REACT_VIEW_TRANSITION_TYPE = /* @__PURE__ */ Symbol.for("react.view_transition");
    var MAYBE_ITERATOR_SYMBOL = Symbol.iterator;
    function getIteratorFn(maybeIterable) {
      if (null === maybeIterable || "object" !== typeof maybeIterable) return null;
      maybeIterable = MAYBE_ITERATOR_SYMBOL && maybeIterable[MAYBE_ITERATOR_SYMBOL] || maybeIterable["@@iterator"];
      return "function" === typeof maybeIterable ? maybeIterable : null;
    }
    var ReactNoopUpdateQueue = {
      isMounted: function() {
        return false;
      },
      enqueueForceUpdate: function() {
      },
      enqueueReplaceState: function() {
      },
      enqueueSetState: function() {
      }
    };
    var assign = Object.assign;
    var emptyObject = {};
    function Component(props, context, updater) {
      this.props = props;
      this.context = context;
      this.refs = emptyObject;
      this.updater = updater || ReactNoopUpdateQueue;
    }
    Component.prototype.isReactComponent = {};
    Component.prototype.setState = function(partialState, callback) {
      if ("object" !== typeof partialState && "function" !== typeof partialState && null != partialState)
        throw Error(
          "takes an object of state variables to update or a function which returns an object of state variables."
        );
      this.updater.enqueueSetState(this, partialState, callback, "setState");
    };
    Component.prototype.forceUpdate = function(callback) {
      this.updater.enqueueForceUpdate(this, callback, "forceUpdate");
    };
    function ComponentDummy() {
    }
    ComponentDummy.prototype = Component.prototype;
    function PureComponent(props, context, updater) {
      this.props = props;
      this.context = context;
      this.refs = emptyObject;
      this.updater = updater || ReactNoopUpdateQueue;
    }
    var pureComponentPrototype = PureComponent.prototype = new ComponentDummy();
    pureComponentPrototype.constructor = PureComponent;
    assign(pureComponentPrototype, Component.prototype);
    pureComponentPrototype.isPureReactComponent = true;
    var isArrayImpl = Array.isArray;
    function noop() {
    }
    var ReactSharedInternals = { H: null, A: null, T: null, S: null };
    var hasOwnProperty = Object.prototype.hasOwnProperty;
    function ReactElement(type, key, props) {
      var refProp = props.ref;
      return {
        $$typeof: REACT_ELEMENT_TYPE,
        type,
        key,
        ref: void 0 !== refProp ? refProp : null,
        props
      };
    }
    function cloneAndReplaceKey(oldElement, newKey) {
      return ReactElement(oldElement.type, newKey, oldElement.props);
    }
    function isValidElement(object) {
      return "object" === typeof object && null !== object && object.$$typeof === REACT_ELEMENT_TYPE;
    }
    function escape(key) {
      var escaperLookup = { "=": "=0", ":": "=2" };
      return "$" + key.replace(/[=:]/g, function(match) {
        return escaperLookup[match];
      });
    }
    var userProvidedKeyEscapeRegex = /\/+/g;
    function getElementKey(element, index) {
      return "object" === typeof element && null !== element && null != element.key ? escape("" + element.key) : index.toString(36);
    }
    function resolveThenable(thenable) {
      switch (thenable.status) {
        case "fulfilled":
          return thenable.value;
        case "rejected":
          throw thenable.reason;
        default:
          switch ("string" === typeof thenable.status ? thenable.then(noop, noop) : (thenable.status = "pending", thenable.then(
            function(fulfilledValue) {
              "pending" === thenable.status && (thenable.status = "fulfilled", thenable.value = fulfilledValue);
            },
            function(error) {
              "pending" === thenable.status && (thenable.status = "rejected", thenable.reason = error);
            }
          )), thenable.status) {
            case "fulfilled":
              return thenable.value;
            case "rejected":
              throw thenable.reason;
          }
      }
      throw thenable;
    }
    function mapIntoArray(children, array, escapedPrefix, nameSoFar, callback) {
      var type = typeof children;
      if ("undefined" === type || "boolean" === type) children = null;
      var invokeCallback = false;
      if (null === children) invokeCallback = true;
      else
        switch (type) {
          case "bigint":
          case "string":
          case "number":
            invokeCallback = true;
            break;
          case "object":
            switch (children.$$typeof) {
              case REACT_ELEMENT_TYPE:
              case REACT_PORTAL_TYPE:
                invokeCallback = true;
                break;
              case REACT_LAZY_TYPE:
                return invokeCallback = children._init, mapIntoArray(
                  invokeCallback(children._payload),
                  array,
                  escapedPrefix,
                  nameSoFar,
                  callback
                );
            }
        }
      if (invokeCallback)
        return callback = callback(children), invokeCallback = "" === nameSoFar ? "." + getElementKey(children, 0) : nameSoFar, isArrayImpl(callback) ? (escapedPrefix = "", null != invokeCallback && (escapedPrefix = invokeCallback.replace(userProvidedKeyEscapeRegex, "$&/") + "/"), mapIntoArray(callback, array, escapedPrefix, "", function(c) {
          return c;
        })) : null != callback && (isValidElement(callback) && (callback = cloneAndReplaceKey(
          callback,
          escapedPrefix + (null == callback.key || children && children.key === callback.key ? "" : ("" + callback.key).replace(
            userProvidedKeyEscapeRegex,
            "$&/"
          ) + "/") + invokeCallback
        )), array.push(callback)), 1;
      invokeCallback = 0;
      var nextNamePrefix = "" === nameSoFar ? "." : nameSoFar + ":";
      if (isArrayImpl(children))
        for (var i = 0; i < children.length; i++)
          nameSoFar = children[i], type = nextNamePrefix + getElementKey(nameSoFar, i), invokeCallback += mapIntoArray(
            nameSoFar,
            array,
            escapedPrefix,
            type,
            callback
          );
      else if (i = getIteratorFn(children), "function" === typeof i)
        for (children = i.call(children), i = 0; !(nameSoFar = children.next()).done; )
          nameSoFar = nameSoFar.value, type = nextNamePrefix + getElementKey(nameSoFar, i++), invokeCallback += mapIntoArray(
            nameSoFar,
            array,
            escapedPrefix,
            type,
            callback
          );
      else if ("object" === type) {
        if ("function" === typeof children.then)
          return mapIntoArray(
            resolveThenable(children),
            array,
            escapedPrefix,
            nameSoFar,
            callback
          );
        array = String(children);
        throw Error(
          "Objects are not valid as a React child (found: " + ("[object Object]" === array ? "object with keys {" + Object.keys(children).join(", ") + "}" : array) + "). If you meant to render a collection of children, use an array instead."
        );
      }
      return invokeCallback;
    }
    function mapChildren(children, func, context) {
      if (null == children) return children;
      var result = [], count = 0;
      mapIntoArray(children, result, "", "", function(child) {
        return func.call(context, child, count++);
      });
      return result;
    }
    function lazyInitializer(payload) {
      if (-1 === payload._status) {
        var ctor = payload._result, thenable = ctor();
        thenable.then(
          function(moduleObject) {
            if (0 === payload._status || -1 === payload._status)
              payload._status = 1, payload._result = moduleObject, void 0 === thenable.status && (thenable.status = "fulfilled", thenable.value = moduleObject);
          },
          function(error) {
            if (0 === payload._status || -1 === payload._status)
              payload._status = 2, payload._result = error, void 0 === thenable.status && (thenable.status = "rejected", thenable.reason = error);
          }
        );
        -1 === payload._status && (payload._status = 0, payload._result = thenable);
      }
      if (1 === payload._status) return payload._result.default;
      throw payload._result;
    }
    var reportGlobalError = "function" === typeof reportError ? reportError : function(error) {
      if ("object" === typeof window && "function" === typeof window.ErrorEvent) {
        var event = new window.ErrorEvent("error", {
          bubbles: true,
          cancelable: true,
          message: "object" === typeof error && null !== error && "string" === typeof error.message ? String(error.message) : String(error),
          error
        });
        if (!window.dispatchEvent(event)) return;
      } else if ("object" === typeof process && "function" === typeof process.emit) {
        process.emit("uncaughtException", error);
        return;
      }
      console.error(error);
    };
    function startTransition(scope) {
      var prevTransition = ReactSharedInternals.T, currentTransition = {};
      currentTransition.types = null !== prevTransition ? prevTransition.types : null;
      ReactSharedInternals.T = currentTransition;
      try {
        var returnValue = scope(), onStartTransitionFinish = ReactSharedInternals.S;
        null !== onStartTransitionFinish && onStartTransitionFinish(currentTransition, returnValue);
        "object" === typeof returnValue && null !== returnValue && "function" === typeof returnValue.then && returnValue.then(noop, reportGlobalError);
      } catch (error) {
        reportGlobalError(error);
      } finally {
        null !== prevTransition && null !== currentTransition.types && (prevTransition.types = currentTransition.types), ReactSharedInternals.T = prevTransition;
      }
    }
    function addTransitionType(type) {
      var transition = ReactSharedInternals.T;
      if (null !== transition) {
        var transitionTypes = transition.types;
        null === transitionTypes ? transition.types = [type] : -1 === transitionTypes.indexOf(type) && transitionTypes.push(type);
      } else startTransition(addTransitionType.bind(null, type));
    }
    var Children = {
      map: mapChildren,
      forEach: function(children, forEachFunc, forEachContext) {
        mapChildren(
          children,
          function() {
            forEachFunc.apply(this, arguments);
          },
          forEachContext
        );
      },
      count: function(children) {
        var n = 0;
        mapChildren(children, function() {
          n++;
        });
        return n;
      },
      toArray: function(children) {
        return mapChildren(children, function(child) {
          return child;
        }) || [];
      },
      only: function(children) {
        if (!isValidElement(children))
          throw Error(
            "React.Children.only expected to receive a single React element child."
          );
        return children;
      }
    };
    exports.Activity = REACT_ACTIVITY_TYPE;
    exports.Children = Children;
    exports.Component = Component;
    exports.Fragment = REACT_FRAGMENT_TYPE;
    exports.Profiler = REACT_PROFILER_TYPE;
    exports.PureComponent = PureComponent;
    exports.StrictMode = REACT_STRICT_MODE_TYPE;
    exports.Suspense = REACT_SUSPENSE_TYPE;
    exports.ViewTransition = REACT_VIEW_TRANSITION_TYPE;
    exports.__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE = ReactSharedInternals;
    exports.__COMPILER_RUNTIME = {
      __proto__: null,
      c: function(size) {
        return ReactSharedInternals.H.useMemoCache(size);
      }
    };
    exports.addTransitionType = addTransitionType;
    exports.cache = function(fn) {
      return function() {
        return fn.apply(null, arguments);
      };
    };
    exports.cacheSignal = function() {
      return null;
    };
    exports.cloneElement = function(element, config, children) {
      if (null === element || void 0 === element)
        throw Error(
          "The argument must be a React element, but you passed " + element + "."
        );
      var props = assign({}, element.props), key = element.key;
      if (null != config)
        for (propName in void 0 !== config.key && (key = "" + config.key), config)
          !hasOwnProperty.call(config, propName) || "key" === propName || "__self" === propName || "__source" === propName || "ref" === propName && void 0 === config.ref || (props[propName] = config[propName]);
      var propName = arguments.length - 2;
      if (1 === propName) props.children = children;
      else if (1 < propName) {
        for (var childArray = Array(propName), i = 0; i < propName; i++)
          childArray[i] = arguments[i + 2];
        props.children = childArray;
      }
      return ReactElement(element.type, key, props);
    };
    exports.createContext = function(defaultValue) {
      defaultValue = {
        $$typeof: REACT_CONTEXT_TYPE,
        _currentValue: defaultValue,
        _currentValue2: defaultValue,
        _threadCount: 0,
        Provider: null,
        Consumer: null
      };
      defaultValue.Provider = defaultValue;
      defaultValue.Consumer = {
        $$typeof: REACT_CONSUMER_TYPE,
        _context: defaultValue
      };
      return defaultValue;
    };
    exports.createElement = function(type, config, children) {
      var propName, props = {}, key = null;
      if (null != config)
        for (propName in void 0 !== config.key && (key = "" + config.key), config)
          hasOwnProperty.call(config, propName) && "key" !== propName && "__self" !== propName && "__source" !== propName && (props[propName] = config[propName]);
      var childrenLength = arguments.length - 2;
      if (1 === childrenLength) props.children = children;
      else if (1 < childrenLength) {
        for (var childArray = Array(childrenLength), i = 0; i < childrenLength; i++)
          childArray[i] = arguments[i + 2];
        props.children = childArray;
      }
      if (type && type.defaultProps)
        for (propName in childrenLength = type.defaultProps, childrenLength)
          void 0 === props[propName] && (props[propName] = childrenLength[propName]);
      return ReactElement(type, key, props);
    };
    exports.createRef = function() {
      return { current: null };
    };
    exports.forwardRef = function(render) {
      return { $$typeof: REACT_FORWARD_REF_TYPE, render };
    };
    exports.isValidElement = isValidElement;
    exports.lazy = function(ctor) {
      return {
        $$typeof: REACT_LAZY_TYPE,
        _payload: { _status: -1, _result: ctor },
        _init: lazyInitializer
      };
    };
    exports.memo = function(type, compare) {
      return {
        $$typeof: REACT_MEMO_TYPE,
        type,
        compare: void 0 === compare ? null : compare
      };
    };
    exports.startTransition = startTransition;
    exports.unstable_useCacheRefresh = function() {
      return ReactSharedInternals.H.useCacheRefresh();
    };
    exports.use = function(usable) {
      return ReactSharedInternals.H.use(usable);
    };
    exports.useActionState = function(action, initialState, permalink) {
      return ReactSharedInternals.H.useActionState(action, initialState, permalink);
    };
    exports.useCallback = function(callback, deps) {
      return ReactSharedInternals.H.useCallback(callback, deps);
    };
    exports.useContext = function(Context) {
      return ReactSharedInternals.H.useContext(Context);
    };
    exports.useDebugValue = function() {
    };
    exports.useDeferredValue = function(value, initialValue) {
      return ReactSharedInternals.H.useDeferredValue(value, initialValue);
    };
    exports.useEffect = function(create, deps) {
      return ReactSharedInternals.H.useEffect(create, deps);
    };
    exports.useEffectEvent = function(callback) {
      return ReactSharedInternals.H.useEffectEvent(callback);
    };
    exports.useId = function() {
      return ReactSharedInternals.H.useId();
    };
    exports.useImperativeHandle = function(ref, create, deps) {
      return ReactSharedInternals.H.useImperativeHandle(ref, create, deps);
    };
    exports.useInsertionEffect = function(create, deps) {
      return ReactSharedInternals.H.useInsertionEffect(create, deps);
    };
    exports.useLayoutEffect = function(create, deps) {
      return ReactSharedInternals.H.useLayoutEffect(create, deps);
    };
    exports.useMemo = function(create, deps) {
      return ReactSharedInternals.H.useMemo(create, deps);
    };
    exports.useOptimistic = function(passthrough, reducer) {
      return ReactSharedInternals.H.useOptimistic(passthrough, reducer);
    };
    exports.useReducer = function(reducer, initialArg, init) {
      return ReactSharedInternals.H.useReducer(reducer, initialArg, init);
    };
    exports.useRef = function(initialValue) {
      return ReactSharedInternals.H.useRef(initialValue);
    };
    exports.useState = function(initialState) {
      return ReactSharedInternals.H.useState(initialState);
    };
    exports.useSyncExternalStore = function(subscribe, getSnapshot, getServerSnapshot) {
      return ReactSharedInternals.H.useSyncExternalStore(
        subscribe,
        getSnapshot,
        getServerSnapshot
      );
    };
    exports.useTransition = function() {
      return ReactSharedInternals.H.useTransition();
    };
    exports.version = "19.3.1";
  }
});

// ../astro-tractstack/node_modules/.pnpm/react@19.3.1/node_modules/react/cjs/react.development.js
var require_react_development = __commonJS({
  "../astro-tractstack/node_modules/.pnpm/react@19.3.1/node_modules/react/cjs/react.development.js"(exports, module) {
    "use strict";
    init_define_import_meta_env();
    "production" !== process.env.NODE_ENV && (function() {
      function defineDeprecationWarning(methodName, info) {
        Object.defineProperty(Component.prototype, methodName, {
          get: function() {
            console.warn(
              "%s(...) is deprecated in plain JavaScript React classes. %s",
              info[0],
              info[1]
            );
          }
        });
      }
      function getIteratorFn(maybeIterable) {
        if (null === maybeIterable || "object" !== typeof maybeIterable)
          return null;
        maybeIterable = MAYBE_ITERATOR_SYMBOL && maybeIterable[MAYBE_ITERATOR_SYMBOL] || maybeIterable["@@iterator"];
        return "function" === typeof maybeIterable ? maybeIterable : null;
      }
      function warnNoop(publicInstance, callerName) {
        publicInstance = (publicInstance = publicInstance.constructor) && (publicInstance.displayName || publicInstance.name) || "ReactClass";
        var warningKey = publicInstance + "." + callerName;
        didWarnStateUpdateForUnmountedComponent[warningKey] || (console.error(
          "Can't call %s on a component that is not yet mounted. This is a no-op, but it might indicate a bug in your application. Instead, assign to `this.state` directly or define a `state = {};` class property with the desired state in the %s component.",
          callerName,
          publicInstance
        ), didWarnStateUpdateForUnmountedComponent[warningKey] = true);
      }
      function Component(props, context, updater) {
        this.props = props;
        this.context = context;
        this.refs = emptyObject;
        this.updater = updater || ReactNoopUpdateQueue;
      }
      function ComponentDummy() {
      }
      function PureComponent(props, context, updater) {
        this.props = props;
        this.context = context;
        this.refs = emptyObject;
        this.updater = updater || ReactNoopUpdateQueue;
      }
      function noop() {
      }
      function testStringCoercion(value) {
        return "" + value;
      }
      function checkKeyStringCoercion(value) {
        try {
          testStringCoercion(value);
          var JSCompiler_inline_result = false;
        } catch (e) {
          JSCompiler_inline_result = true;
        }
        if (JSCompiler_inline_result) {
          JSCompiler_inline_result = console;
          var JSCompiler_temp_const = JSCompiler_inline_result.error;
          var JSCompiler_inline_result$jscomp$0 = "function" === typeof Symbol && Symbol.toStringTag && value[Symbol.toStringTag] || value.constructor.name || "Object";
          JSCompiler_temp_const.call(
            JSCompiler_inline_result,
            "The provided key is an unsupported type %s. This value must be coerced to a string before using it here.",
            JSCompiler_inline_result$jscomp$0
          );
          return testStringCoercion(value);
        }
      }
      function getComponentNameFromType(type) {
        if (null == type) return null;
        if ("function" === typeof type)
          return type.$$typeof === REACT_CLIENT_REFERENCE ? null : type.displayName || type.name || null;
        if ("string" === typeof type) return type;
        switch (type) {
          case REACT_FRAGMENT_TYPE:
            return "Fragment";
          case REACT_PROFILER_TYPE:
            return "Profiler";
          case REACT_STRICT_MODE_TYPE:
            return "StrictMode";
          case REACT_SUSPENSE_TYPE:
            return "Suspense";
          case REACT_SUSPENSE_LIST_TYPE:
            return "SuspenseList";
          case REACT_ACTIVITY_TYPE:
            return "Activity";
          case REACT_VIEW_TRANSITION_TYPE:
            return "ViewTransition";
        }
        if ("object" === typeof type)
          switch ("number" === typeof type.tag && console.error(
            "Received an unexpected object in getComponentNameFromType(). This is likely a bug in React. Please file an issue."
          ), type.$$typeof) {
            case REACT_PORTAL_TYPE:
              return "Portal";
            case REACT_CONTEXT_TYPE:
              return type.displayName || "Context";
            case REACT_CONSUMER_TYPE:
              return (type._context.displayName || "Context") + ".Consumer";
            case REACT_FORWARD_REF_TYPE:
              var innerType = type.render;
              type = type.displayName;
              type || (type = innerType.displayName || innerType.name || "", type = "" !== type ? "ForwardRef(" + type + ")" : "ForwardRef");
              return type;
            case REACT_MEMO_TYPE:
              return innerType = type.displayName || null, null !== innerType ? innerType : getComponentNameFromType(type.type) || "Memo";
            case REACT_LAZY_TYPE:
              innerType = type._payload;
              type = type._init;
              try {
                return getComponentNameFromType(type(innerType));
              } catch (x) {
              }
          }
        return null;
      }
      function getTaskName(type) {
        if (type === REACT_FRAGMENT_TYPE) return "<>";
        if ("object" === typeof type && null !== type && type.$$typeof === REACT_LAZY_TYPE)
          return "<...>";
        try {
          var name = getComponentNameFromType(type);
          return name ? "<" + name + ">" : "<...>";
        } catch (x) {
          return "<...>";
        }
      }
      function getOwner() {
        var dispatcher = ReactSharedInternals.A;
        return null === dispatcher ? null : dispatcher.getOwner();
      }
      function UnknownOwner() {
        return Error("react-stack-top-frame");
      }
      function hasValidKey(config) {
        if (hasOwnProperty.call(config, "key")) {
          var getter = Object.getOwnPropertyDescriptor(config, "key").get;
          if (getter && getter.isReactWarning) return false;
        }
        return void 0 !== config.key;
      }
      function defineKeyPropWarningGetter(props, displayName) {
        function warnAboutAccessingKey() {
          specialPropKeyWarningShown || (specialPropKeyWarningShown = true, console.error(
            "%s: `key` is not a prop. Trying to access it will result in `undefined` being returned. If you need to access the same value within the child component, you should pass it as a different prop. (https://react.dev/link/special-props)",
            displayName
          ));
        }
        warnAboutAccessingKey.isReactWarning = true;
        Object.defineProperty(props, "key", {
          get: warnAboutAccessingKey,
          configurable: true
        });
      }
      function elementRefGetterWithDeprecationWarning() {
        var componentName = getComponentNameFromType(this.type);
        didWarnAboutElementRef[componentName] || (didWarnAboutElementRef[componentName] = true, console.error(
          "Accessing element.ref was removed in React 19. ref is now a regular prop. It will be removed from the JSX Element type in a future release."
        ));
        componentName = this.props.ref;
        return void 0 !== componentName ? componentName : null;
      }
      function ReactElement(type, key, props, owner, debugStack, debugTask) {
        var refProp = props.ref;
        type = {
          $$typeof: REACT_ELEMENT_TYPE,
          type,
          key,
          props,
          _owner: owner
        };
        null !== (void 0 !== refProp ? refProp : null) ? Object.defineProperty(type, "ref", {
          enumerable: false,
          get: elementRefGetterWithDeprecationWarning
        }) : Object.defineProperty(type, "ref", { enumerable: false, value: null });
        type._store = {};
        Object.defineProperty(type._store, "validated", {
          configurable: false,
          enumerable: false,
          writable: true,
          value: 0
        });
        Object.defineProperty(type, "_debugInfo", {
          configurable: false,
          enumerable: false,
          writable: true,
          value: null
        });
        Object.defineProperty(type, "_debugStack", {
          configurable: false,
          enumerable: false,
          writable: true,
          value: debugStack
        });
        Object.defineProperty(type, "_debugTask", {
          configurable: false,
          enumerable: false,
          writable: true,
          value: debugTask
        });
        Object.freeze && (Object.freeze(type.props), Object.freeze(type));
        return type;
      }
      function cloneAndReplaceKey(oldElement, newKey) {
        newKey = ReactElement(
          oldElement.type,
          newKey,
          oldElement.props,
          oldElement._owner,
          oldElement._debugStack,
          oldElement._debugTask
        );
        oldElement._store && (newKey._store.validated = oldElement._store.validated);
        return newKey;
      }
      function validateChildKeys(node) {
        isValidElement(node) ? node._store && (node._store.validated = 1) : "object" === typeof node && null !== node && node.$$typeof === REACT_LAZY_TYPE && ("fulfilled" === node._payload.status ? isValidElement(node._payload.value) && node._payload.value._store && (node._payload.value._store.validated = 1) : node._store && (node._store.validated = 1));
      }
      function isValidElement(object) {
        return "object" === typeof object && null !== object && object.$$typeof === REACT_ELEMENT_TYPE;
      }
      function escape(key) {
        var escaperLookup = { "=": "=0", ":": "=2" };
        return "$" + key.replace(/[=:]/g, function(match) {
          return escaperLookup[match];
        });
      }
      function getElementKey(element, index) {
        return "object" === typeof element && null !== element && null != element.key ? (checkKeyStringCoercion(element.key), escape("" + element.key)) : index.toString(36);
      }
      function resolveThenable(thenable) {
        switch (thenable.status) {
          case "fulfilled":
            return thenable.value;
          case "rejected":
            throw thenable.reason;
          default:
            switch ("string" === typeof thenable.status ? thenable.then(noop, noop) : (thenable.status = "pending", thenable.then(
              function(fulfilledValue) {
                "pending" === thenable.status && (thenable.status = "fulfilled", thenable.value = fulfilledValue);
              },
              function(error) {
                "pending" === thenable.status && (thenable.status = "rejected", thenable.reason = error);
              }
            )), thenable.status) {
              case "fulfilled":
                return thenable.value;
              case "rejected":
                throw thenable.reason;
            }
        }
        throw thenable;
      }
      function mapIntoArray(children, array, escapedPrefix, nameSoFar, callback) {
        var type = typeof children;
        if ("undefined" === type || "boolean" === type) children = null;
        var invokeCallback = false;
        if (null === children) invokeCallback = true;
        else
          switch (type) {
            case "bigint":
            case "string":
            case "number":
              invokeCallback = true;
              break;
            case "object":
              switch (children.$$typeof) {
                case REACT_ELEMENT_TYPE:
                case REACT_PORTAL_TYPE:
                  invokeCallback = true;
                  break;
                case REACT_LAZY_TYPE:
                  return invokeCallback = children._init, mapIntoArray(
                    invokeCallback(children._payload),
                    array,
                    escapedPrefix,
                    nameSoFar,
                    callback
                  );
              }
          }
        if (invokeCallback) {
          invokeCallback = children;
          callback = callback(invokeCallback);
          var childKey = "" === nameSoFar ? "." + getElementKey(invokeCallback, 0) : nameSoFar;
          isArrayImpl(callback) ? (escapedPrefix = "", null != childKey && (escapedPrefix = childKey.replace(userProvidedKeyEscapeRegex, "$&/") + "/"), mapIntoArray(callback, array, escapedPrefix, "", function(c) {
            return c;
          })) : null != callback && (isValidElement(callback) && (null != callback.key && (invokeCallback && invokeCallback.key === callback.key || checkKeyStringCoercion(callback.key)), escapedPrefix = cloneAndReplaceKey(
            callback,
            escapedPrefix + (null == callback.key || invokeCallback && invokeCallback.key === callback.key ? "" : ("" + callback.key).replace(
              userProvidedKeyEscapeRegex,
              "$&/"
            ) + "/") + childKey
          ), "" !== nameSoFar && null != invokeCallback && isValidElement(invokeCallback) && null == invokeCallback.key && invokeCallback._store && !invokeCallback._store.validated && (escapedPrefix._store.validated = 2), callback = escapedPrefix), array.push(callback));
          return 1;
        }
        invokeCallback = 0;
        childKey = "" === nameSoFar ? "." : nameSoFar + ":";
        if (isArrayImpl(children))
          for (var i = 0; i < children.length; i++)
            nameSoFar = children[i], type = childKey + getElementKey(nameSoFar, i), invokeCallback += mapIntoArray(
              nameSoFar,
              array,
              escapedPrefix,
              type,
              callback
            );
        else if (i = getIteratorFn(children), "function" === typeof i)
          for (i === children.entries && (didWarnAboutMaps || console.warn(
            "Using Maps as children is not supported. Use an array of keyed ReactElements instead."
          ), didWarnAboutMaps = true), children = i.call(children), i = 0; !(nameSoFar = children.next()).done; )
            nameSoFar = nameSoFar.value, type = childKey + getElementKey(nameSoFar, i++), invokeCallback += mapIntoArray(
              nameSoFar,
              array,
              escapedPrefix,
              type,
              callback
            );
        else if ("object" === type) {
          if ("function" === typeof children.then)
            return mapIntoArray(
              resolveThenable(children),
              array,
              escapedPrefix,
              nameSoFar,
              callback
            );
          array = String(children);
          throw Error(
            "Objects are not valid as a React child (found: " + ("[object Object]" === array ? "object with keys {" + Object.keys(children).join(", ") + "}" : array) + "). If you meant to render a collection of children, use an array instead."
          );
        }
        return invokeCallback;
      }
      function mapChildren(children, func, context) {
        if (null == children) return children;
        var result = [], count = 0;
        mapIntoArray(children, result, "", "", function(child) {
          return func.call(context, child, count++);
        });
        return result;
      }
      function lazyInitializer(payload) {
        if (-1 === payload._status) {
          var resolveDebugValue = null, rejectDebugValue = null, ioInfo = payload._ioInfo;
          null != ioInfo && (ioInfo.start = ioInfo.end = performance.now(), ioInfo.value = new Promise(function(resolve, reject) {
            resolveDebugValue = resolve;
            rejectDebugValue = reject;
          }));
          ioInfo = payload._result;
          var thenable = ioInfo();
          thenable.then(
            function(moduleObject) {
              if (0 === payload._status || -1 === payload._status) {
                payload._status = 1;
                payload._result = moduleObject;
                var _ioInfo = payload._ioInfo;
                if (null != _ioInfo) {
                  _ioInfo.end = performance.now();
                  var debugValue = null == moduleObject ? void 0 : moduleObject.default;
                  resolveDebugValue(debugValue);
                  _ioInfo.value.status = "fulfilled";
                  _ioInfo.value.value = debugValue;
                }
                void 0 === thenable.status && (thenable.status = "fulfilled", thenable.value = moduleObject);
              }
            },
            function(error) {
              if (0 === payload._status || -1 === payload._status) {
                payload._status = 2;
                payload._result = error;
                var _ioInfo2 = payload._ioInfo;
                null != _ioInfo2 && (_ioInfo2.end = performance.now(), _ioInfo2.value.then(noop, noop), rejectDebugValue(error), _ioInfo2.value.status = "rejected", _ioInfo2.value.reason = error);
                void 0 === thenable.status && (thenable.status = "rejected", thenable.reason = error);
              }
            }
          );
          ioInfo = payload._ioInfo;
          if (null != ioInfo) {
            var displayName = thenable.displayName;
            "string" === typeof displayName && (ioInfo.name = displayName);
          }
          -1 === payload._status && (payload._status = 0, payload._result = thenable);
        }
        if (1 === payload._status)
          return ioInfo = payload._result, void 0 === ioInfo && console.error(
            "lazy: Expected the result of a dynamic import() call. Instead received: %s\n\nYour code should look like: \n  const MyComponent = lazy(() => import('./MyComponent'))\n\nDid you accidentally put curly braces around the import?",
            ioInfo
          ), "default" in ioInfo || console.error(
            "lazy: Expected the result of a dynamic import() call. Instead received: %s\n\nYour code should look like: \n  const MyComponent = lazy(() => import('./MyComponent'))",
            ioInfo
          ), ioInfo.default;
        throw payload._result;
      }
      function resolveDispatcher() {
        var dispatcher = ReactSharedInternals.H;
        null === dispatcher && console.error(
          "Invalid hook call. Hooks can only be called inside of the body of a function component. This could happen for one of the following reasons:\n1. You might have mismatching versions of React and the renderer (such as React DOM)\n2. You might be breaking the Rules of Hooks\n3. You might have more than one copy of React in the same app\nSee https://react.dev/link/invalid-hook-call for tips about how to debug and fix this problem."
        );
        return dispatcher;
      }
      function releaseAsyncTransition() {
        ReactSharedInternals.asyncTransitions--;
      }
      function startTransition(scope) {
        var prevTransition = ReactSharedInternals.T, currentTransition = {};
        currentTransition.types = null !== prevTransition ? prevTransition.types : null;
        currentTransition._updatedFibers = /* @__PURE__ */ new Set();
        ReactSharedInternals.T = currentTransition;
        try {
          var returnValue = scope(), onStartTransitionFinish = ReactSharedInternals.S;
          null !== onStartTransitionFinish && onStartTransitionFinish(currentTransition, returnValue);
          "object" === typeof returnValue && null !== returnValue && "function" === typeof returnValue.then && (ReactSharedInternals.asyncTransitions++, returnValue.then(releaseAsyncTransition, releaseAsyncTransition), returnValue.then(noop, reportGlobalError));
        } catch (error) {
          reportGlobalError(error);
        } finally {
          null === prevTransition && currentTransition._updatedFibers && (scope = currentTransition._updatedFibers.size, currentTransition._updatedFibers.clear(), 10 < scope && console.warn(
            "Detected a large number of updates inside startTransition. If this is due to a subscription please re-write it to use React provided hooks. Otherwise concurrent mode guarantees are off the table."
          )), null !== prevTransition && null !== currentTransition.types && (null !== prevTransition.types && prevTransition.types !== currentTransition.types && console.error(
            "We expected inner Transitions to have transferred the outer types set and that you cannot add to the outer Transition while inside the inner.This is a bug in React."
          ), prevTransition.types = currentTransition.types), ReactSharedInternals.T = prevTransition;
        }
      }
      function addTransitionType(type) {
        var transition = ReactSharedInternals.T;
        if (null !== transition) {
          var transitionTypes = transition.types;
          null === transitionTypes ? transition.types = [type] : -1 === transitionTypes.indexOf(type) && transitionTypes.push(type);
        } else
          0 === ReactSharedInternals.asyncTransitions && console.error(
            "addTransitionType can only be called inside a `startTransition()` callback. It must be associated with a specific Transition."
          ), startTransition(addTransitionType.bind(null, type));
      }
      function enqueueTask(task) {
        if (null === enqueueTaskImpl)
          try {
            var requireString = ("require" + Math.random()).slice(0, 7);
            enqueueTaskImpl = (module && module[requireString]).call(
              module,
              "timers"
            ).setImmediate;
          } catch (_err) {
            enqueueTaskImpl = function(callback) {
              false === didWarnAboutMessageChannel && (didWarnAboutMessageChannel = true, "undefined" === typeof MessageChannel && console.error(
                "This browser does not have a MessageChannel implementation, so enqueuing tasks via await act(async () => ...) will fail. Please file an issue at https://github.com/facebook/react/issues if you encounter this warning."
              ));
              var channel = new MessageChannel();
              channel.port1.onmessage = callback;
              channel.port2.postMessage(void 0);
            };
          }
        return enqueueTaskImpl(task);
      }
      function aggregateErrors(errors) {
        return 1 < errors.length && "function" === typeof AggregateError ? new AggregateError(errors) : errors[0];
      }
      function popActScope(prevActQueue, prevActScopeDepth) {
        prevActScopeDepth !== actScopeDepth - 1 && console.error(
          "You seem to have overlapping act() calls, this is not supported. Be sure to await previous act() calls before making a new one. "
        );
        actScopeDepth = prevActScopeDepth;
      }
      function recursivelyFlushAsyncActWork(returnValue, resolve, reject) {
        var queue = ReactSharedInternals.actQueue;
        if (null !== queue)
          if (0 !== queue.length)
            try {
              flushActQueue(queue);
              enqueueTask(function() {
                return recursivelyFlushAsyncActWork(returnValue, resolve, reject);
              });
              return;
            } catch (error) {
              ReactSharedInternals.thrownErrors.push(error);
            }
          else ReactSharedInternals.actQueue = null;
        0 < ReactSharedInternals.thrownErrors.length ? (queue = aggregateErrors(ReactSharedInternals.thrownErrors), ReactSharedInternals.thrownErrors.length = 0, reject(queue)) : resolve(returnValue);
      }
      function flushActQueue(queue) {
        if (!isFlushing) {
          isFlushing = true;
          var i = 0;
          try {
            for (; i < queue.length; i++) {
              var callback = queue[i];
              do {
                ReactSharedInternals.didUsePromise = false;
                var continuation = callback(false);
                if (null !== continuation) {
                  if (ReactSharedInternals.didUsePromise) {
                    queue[i] = callback;
                    queue.splice(0, i);
                    return;
                  }
                  callback = continuation;
                } else break;
              } while (1);
            }
            queue.length = 0;
          } catch (error) {
            queue.splice(0, i + 1), ReactSharedInternals.thrownErrors.push(error);
          } finally {
            isFlushing = false;
          }
        }
      }
      "undefined" !== typeof __REACT_DEVTOOLS_GLOBAL_HOOK__ && "function" === typeof __REACT_DEVTOOLS_GLOBAL_HOOK__.registerInternalModuleStart && __REACT_DEVTOOLS_GLOBAL_HOOK__.registerInternalModuleStart(Error());
      var REACT_ELEMENT_TYPE = /* @__PURE__ */ Symbol.for("react.transitional.element"), REACT_PORTAL_TYPE = /* @__PURE__ */ Symbol.for("react.portal"), REACT_FRAGMENT_TYPE = /* @__PURE__ */ Symbol.for("react.fragment"), REACT_STRICT_MODE_TYPE = /* @__PURE__ */ Symbol.for("react.strict_mode"), REACT_PROFILER_TYPE = /* @__PURE__ */ Symbol.for("react.profiler"), REACT_CONSUMER_TYPE = /* @__PURE__ */ Symbol.for("react.consumer"), REACT_CONTEXT_TYPE = /* @__PURE__ */ Symbol.for("react.context"), REACT_FORWARD_REF_TYPE = /* @__PURE__ */ Symbol.for("react.forward_ref"), REACT_SUSPENSE_TYPE = /* @__PURE__ */ Symbol.for("react.suspense"), REACT_SUSPENSE_LIST_TYPE = /* @__PURE__ */ Symbol.for("react.suspense_list"), REACT_MEMO_TYPE = /* @__PURE__ */ Symbol.for("react.memo"), REACT_LAZY_TYPE = /* @__PURE__ */ Symbol.for("react.lazy"), REACT_ACTIVITY_TYPE = /* @__PURE__ */ Symbol.for("react.activity"), REACT_VIEW_TRANSITION_TYPE = /* @__PURE__ */ Symbol.for("react.view_transition"), MAYBE_ITERATOR_SYMBOL = Symbol.iterator, didWarnStateUpdateForUnmountedComponent = {}, ReactNoopUpdateQueue = {
        isMounted: function() {
          return false;
        },
        enqueueForceUpdate: function(publicInstance) {
          warnNoop(publicInstance, "forceUpdate");
        },
        enqueueReplaceState: function(publicInstance) {
          warnNoop(publicInstance, "replaceState");
        },
        enqueueSetState: function(publicInstance) {
          warnNoop(publicInstance, "setState");
        }
      }, assign = Object.assign, emptyObject = {};
      Object.freeze(emptyObject);
      Component.prototype.isReactComponent = {};
      Component.prototype.setState = function(partialState, callback) {
        if ("object" !== typeof partialState && "function" !== typeof partialState && null != partialState)
          throw Error(
            "takes an object of state variables to update or a function which returns an object of state variables."
          );
        this.updater.enqueueSetState(this, partialState, callback, "setState");
      };
      Component.prototype.forceUpdate = function(callback) {
        this.updater.enqueueForceUpdate(this, callback, "forceUpdate");
      };
      var deprecatedAPIs = {
        isMounted: [
          "isMounted",
          "Instead, make sure to clean up subscriptions and pending requests in componentWillUnmount to prevent memory leaks."
        ],
        replaceState: [
          "replaceState",
          "Refactor your code to use setState instead (see https://github.com/facebook/react/issues/3236)."
        ]
      };
      for (fnName in deprecatedAPIs)
        deprecatedAPIs.hasOwnProperty(fnName) && defineDeprecationWarning(fnName, deprecatedAPIs[fnName]);
      ComponentDummy.prototype = Component.prototype;
      deprecatedAPIs = PureComponent.prototype = new ComponentDummy();
      deprecatedAPIs.constructor = PureComponent;
      assign(deprecatedAPIs, Component.prototype);
      deprecatedAPIs.isPureReactComponent = true;
      var isArrayImpl = Array.isArray, REACT_CLIENT_REFERENCE = /* @__PURE__ */ Symbol.for("react.client.reference"), ReactSharedInternals = {
        H: null,
        A: null,
        T: null,
        S: null,
        actQueue: null,
        asyncTransitions: 0,
        isBatchingLegacy: false,
        didScheduleLegacyUpdate: false,
        didUsePromise: false,
        thrownErrors: [],
        getCurrentStack: null,
        recentlyCreatedOwnerStacks: 0
      }, hasOwnProperty = Object.prototype.hasOwnProperty, createTask = console.createTask ? console.createTask : function() {
        return null;
      };
      deprecatedAPIs = {
        react_stack_bottom_frame: function(callStackForError) {
          return callStackForError();
        }
      };
      var specialPropKeyWarningShown, didWarnAboutOldJSXRuntime;
      var didWarnAboutElementRef = {};
      var unknownOwnerDebugStack = deprecatedAPIs.react_stack_bottom_frame.bind(
        deprecatedAPIs,
        UnknownOwner
      )();
      var unknownOwnerDebugTask = createTask(getTaskName(UnknownOwner));
      var didWarnAboutMaps = false, userProvidedKeyEscapeRegex = /\/+/g, reportGlobalError = "function" === typeof reportError ? reportError : function(error) {
        if ("object" === typeof window && "function" === typeof window.ErrorEvent) {
          var event = new window.ErrorEvent("error", {
            bubbles: true,
            cancelable: true,
            message: "object" === typeof error && null !== error && "string" === typeof error.message ? String(error.message) : String(error),
            error
          });
          if (!window.dispatchEvent(event)) return;
        } else if ("object" === typeof process && "function" === typeof process.emit) {
          process.emit("uncaughtException", error);
          return;
        }
        console.error(error);
      }, didWarnAboutMessageChannel = false, enqueueTaskImpl = null, actScopeDepth = 0, didWarnNoAwaitAct = false, isFlushing = false, queueSeveralMicrotasks = "function" === typeof queueMicrotask ? function(callback) {
        queueMicrotask(function() {
          return queueMicrotask(callback);
        });
      } : enqueueTask;
      deprecatedAPIs = Object.freeze({
        __proto__: null,
        c: function(size) {
          return resolveDispatcher().useMemoCache(size);
        }
      });
      var fnName = {
        map: mapChildren,
        forEach: function(children, forEachFunc, forEachContext) {
          mapChildren(
            children,
            function() {
              forEachFunc.apply(this, arguments);
            },
            forEachContext
          );
        },
        count: function(children) {
          var n = 0;
          mapChildren(children, function() {
            n++;
          });
          return n;
        },
        toArray: function(children) {
          return mapChildren(children, function(child) {
            return child;
          }) || [];
        },
        only: function(children) {
          if (!isValidElement(children))
            throw Error(
              "React.Children.only expected to receive a single React element child."
            );
          return children;
        }
      };
      exports.Activity = REACT_ACTIVITY_TYPE;
      exports.Children = fnName;
      exports.Component = Component;
      exports.Fragment = REACT_FRAGMENT_TYPE;
      exports.Profiler = REACT_PROFILER_TYPE;
      exports.PureComponent = PureComponent;
      exports.StrictMode = REACT_STRICT_MODE_TYPE;
      exports.Suspense = REACT_SUSPENSE_TYPE;
      exports.ViewTransition = REACT_VIEW_TRANSITION_TYPE;
      exports.__CLIENT_INTERNALS_DO_NOT_USE_OR_WARN_USERS_THEY_CANNOT_UPGRADE = ReactSharedInternals;
      exports.__COMPILER_RUNTIME = deprecatedAPIs;
      exports.act = function(callback) {
        var prevActQueue = ReactSharedInternals.actQueue, prevActScopeDepth = actScopeDepth;
        actScopeDepth++;
        var queue = ReactSharedInternals.actQueue = null !== prevActQueue ? prevActQueue : [], didAwaitActCall = false;
        try {
          var result = callback();
        } catch (error) {
          ReactSharedInternals.thrownErrors.push(error);
        }
        if (0 < ReactSharedInternals.thrownErrors.length)
          throw popActScope(prevActQueue, prevActScopeDepth), callback = aggregateErrors(ReactSharedInternals.thrownErrors), ReactSharedInternals.thrownErrors.length = 0, callback;
        if (null !== result && "object" === typeof result && "function" === typeof result.then) {
          var thenable = result;
          queueSeveralMicrotasks(function() {
            didAwaitActCall || didWarnNoAwaitAct || (didWarnNoAwaitAct = true, console.error(
              "You called act(async () => ...) without await. This could lead to unexpected testing behaviour, interleaving multiple act calls and mixing their scopes. You should - await act(async () => ...);"
            ));
          });
          return {
            then: function(resolve, reject) {
              didAwaitActCall = true;
              thenable.then(
                function(returnValue) {
                  popActScope(prevActQueue, prevActScopeDepth);
                  if (0 === prevActScopeDepth) {
                    try {
                      flushActQueue(queue), enqueueTask(function() {
                        return recursivelyFlushAsyncActWork(
                          returnValue,
                          resolve,
                          reject
                        );
                      });
                    } catch (error$0) {
                      ReactSharedInternals.thrownErrors.push(error$0);
                    }
                    if (0 < ReactSharedInternals.thrownErrors.length) {
                      var _thrownError = aggregateErrors(
                        ReactSharedInternals.thrownErrors
                      );
                      ReactSharedInternals.thrownErrors.length = 0;
                      reject(_thrownError);
                    }
                  } else resolve(returnValue);
                },
                function(error) {
                  popActScope(prevActQueue, prevActScopeDepth);
                  0 < ReactSharedInternals.thrownErrors.length ? (error = aggregateErrors(
                    ReactSharedInternals.thrownErrors
                  ), ReactSharedInternals.thrownErrors.length = 0, reject(error)) : reject(error);
                }
              );
            }
          };
        }
        var returnValue$jscomp$0 = result;
        popActScope(prevActQueue, prevActScopeDepth);
        0 === prevActScopeDepth && (flushActQueue(queue), 0 !== queue.length && queueSeveralMicrotasks(function() {
          didAwaitActCall || didWarnNoAwaitAct || (didWarnNoAwaitAct = true, console.error(
            "A component suspended inside an `act` scope, but the `act` call was not awaited. When testing React components that depend on asynchronous data, you must await the result:\n\nawait act(() => ...)"
          ));
        }), ReactSharedInternals.actQueue = null);
        if (0 < ReactSharedInternals.thrownErrors.length)
          throw callback = aggregateErrors(ReactSharedInternals.thrownErrors), ReactSharedInternals.thrownErrors.length = 0, callback;
        return {
          then: function(resolve, reject) {
            didAwaitActCall = true;
            0 === prevActScopeDepth ? (ReactSharedInternals.actQueue = queue, enqueueTask(function() {
              return recursivelyFlushAsyncActWork(
                returnValue$jscomp$0,
                resolve,
                reject
              );
            })) : resolve(returnValue$jscomp$0);
          }
        };
      };
      exports.addTransitionType = addTransitionType;
      exports.cache = function(fn) {
        return function() {
          return fn.apply(null, arguments);
        };
      };
      exports.cacheSignal = function() {
        return null;
      };
      exports.captureOwnerStack = function() {
        var getCurrentStack = ReactSharedInternals.getCurrentStack;
        return null === getCurrentStack ? null : getCurrentStack();
      };
      exports.cloneElement = function(element, config, children) {
        if (null === element || void 0 === element)
          throw Error(
            "The argument must be a React element, but you passed " + element + "."
          );
        var props = assign({}, element.props), key = element.key, owner = element._owner;
        if (null != config) {
          var JSCompiler_inline_result;
          a: {
            if (hasOwnProperty.call(config, "ref") && (JSCompiler_inline_result = Object.getOwnPropertyDescriptor(
              config,
              "ref"
            ).get) && JSCompiler_inline_result.isReactWarning) {
              JSCompiler_inline_result = false;
              break a;
            }
            JSCompiler_inline_result = void 0 !== config.ref;
          }
          JSCompiler_inline_result && (owner = getOwner());
          hasValidKey(config) && (checkKeyStringCoercion(config.key), key = "" + config.key);
          for (propName in config)
            !hasOwnProperty.call(config, propName) || "key" === propName || "__self" === propName || "__source" === propName || "ref" === propName && void 0 === config.ref || (props[propName] = config[propName]);
        }
        var propName = arguments.length - 2;
        if (1 === propName) props.children = children;
        else if (1 < propName) {
          JSCompiler_inline_result = Array(propName);
          for (var i = 0; i < propName; i++)
            JSCompiler_inline_result[i] = arguments[i + 2];
          props.children = JSCompiler_inline_result;
        }
        props = ReactElement(
          element.type,
          key,
          props,
          owner,
          element._debugStack,
          element._debugTask
        );
        for (key = 2; key < arguments.length; key++)
          validateChildKeys(arguments[key]);
        return props;
      };
      exports.createContext = function(defaultValue) {
        defaultValue = {
          $$typeof: REACT_CONTEXT_TYPE,
          _currentValue: defaultValue,
          _currentValue2: defaultValue,
          _threadCount: 0,
          Provider: null,
          Consumer: null
        };
        defaultValue.Provider = defaultValue;
        defaultValue.Consumer = {
          $$typeof: REACT_CONSUMER_TYPE,
          _context: defaultValue
        };
        defaultValue._currentRenderer = null;
        defaultValue._currentRenderer2 = null;
        return defaultValue;
      };
      exports.createElement = function(type, config, children) {
        for (var i = 2; i < arguments.length; i++)
          validateChildKeys(arguments[i]);
        var propName;
        i = {};
        var key = null;
        if (null != config)
          for (propName in didWarnAboutOldJSXRuntime || !("__self" in config) || "key" in config || (didWarnAboutOldJSXRuntime = true, console.warn(
            "Your app (or one of its dependencies) is using an outdated JSX transform. Update to the modern JSX transform for faster performance: https://react.dev/link/new-jsx-transform"
          )), hasValidKey(config) && (checkKeyStringCoercion(config.key), key = "" + config.key), config)
            hasOwnProperty.call(config, propName) && "key" !== propName && "__self" !== propName && "__source" !== propName && (i[propName] = config[propName]);
        var childrenLength = arguments.length - 2;
        if (1 === childrenLength) i.children = children;
        else if (1 < childrenLength) {
          for (var childArray = Array(childrenLength), _i = 0; _i < childrenLength; _i++)
            childArray[_i] = arguments[_i + 2];
          Object.freeze && Object.freeze(childArray);
          i.children = childArray;
        }
        if (type && type.defaultProps)
          for (propName in childrenLength = type.defaultProps, childrenLength)
            void 0 === i[propName] && (i[propName] = childrenLength[propName]);
        key && defineKeyPropWarningGetter(
          i,
          "function" === typeof type ? type.displayName || type.name || "Unknown" : type
        );
        (propName = 1e4 > ReactSharedInternals.recentlyCreatedOwnerStacks++) ? (childArray = Error.stackTraceLimit, Error.stackTraceLimit = 10, childrenLength = Error("react-stack-top-frame"), Error.stackTraceLimit = childArray) : childrenLength = unknownOwnerDebugStack;
        return ReactElement(
          type,
          key,
          i,
          getOwner(),
          childrenLength,
          propName ? createTask(getTaskName(type)) : unknownOwnerDebugTask
        );
      };
      exports.createRef = function() {
        var refObject = { current: null };
        Object.seal(refObject);
        return refObject;
      };
      exports.forwardRef = function(render) {
        null != render && render.$$typeof === REACT_MEMO_TYPE ? console.error(
          "forwardRef requires a render function but received a `memo` component. Instead of forwardRef(memo(...)), use memo(forwardRef(...))."
        ) : "function" !== typeof render ? console.error(
          "forwardRef requires a render function but was given %s.",
          null === render ? "null" : typeof render
        ) : 0 !== render.length && 2 !== render.length && console.error(
          "forwardRef render functions accept exactly two parameters: props and ref. %s",
          1 === render.length ? "Did you forget to use the ref parameter?" : "Any additional parameter will be undefined."
        );
        null != render && null != render.defaultProps && console.error(
          "forwardRef render functions do not support defaultProps. Did you accidentally pass a React component?"
        );
        var elementType = { $$typeof: REACT_FORWARD_REF_TYPE, render }, ownName;
        Object.defineProperty(elementType, "displayName", {
          enumerable: false,
          configurable: true,
          get: function() {
            return ownName;
          },
          set: function(name) {
            ownName = name;
            render.name || render.displayName || (Object.defineProperty(render, "name", { value: name }), render.displayName = name);
          }
        });
        return elementType;
      };
      exports.isValidElement = isValidElement;
      exports.lazy = function(ctor) {
        ctor = { _status: -1, _result: ctor };
        var lazyType = {
          $$typeof: REACT_LAZY_TYPE,
          _payload: ctor,
          _init: lazyInitializer
        }, ioInfo = {
          name: "lazy",
          start: -1,
          end: -1,
          value: null,
          owner: null,
          debugStack: Error("react-stack-top-frame"),
          debugTask: console.createTask ? console.createTask("lazy()") : null
        };
        ctor._ioInfo = ioInfo;
        lazyType._debugInfo = [{ awaited: ioInfo }];
        return lazyType;
      };
      exports.memo = function(type, compare) {
        null == type && console.error(
          "memo: The first argument must be a component. Instead received: %s",
          null === type ? "null" : typeof type
        );
        compare = {
          $$typeof: REACT_MEMO_TYPE,
          type,
          compare: void 0 === compare ? null : compare
        };
        var ownName;
        Object.defineProperty(compare, "displayName", {
          enumerable: false,
          configurable: true,
          get: function() {
            return ownName;
          },
          set: function(name) {
            ownName = name;
            type.name || type.displayName || (Object.defineProperty(type, "name", { value: name }), type.displayName = name);
          }
        });
        return compare;
      };
      exports.startTransition = startTransition;
      exports.unstable_useCacheRefresh = function() {
        return resolveDispatcher().useCacheRefresh();
      };
      exports.use = function(usable) {
        return resolveDispatcher().use(usable);
      };
      exports.useActionState = function(action, initialState, permalink) {
        return resolveDispatcher().useActionState(
          action,
          initialState,
          permalink
        );
      };
      exports.useCallback = function(callback, deps) {
        return resolveDispatcher().useCallback(callback, deps);
      };
      exports.useContext = function(Context) {
        var dispatcher = resolveDispatcher();
        Context.$$typeof === REACT_CONSUMER_TYPE && console.error(
          "Calling useContext(Context.Consumer) is not supported and will cause bugs. Did you mean to call useContext(Context) instead?"
        );
        return dispatcher.useContext(Context);
      };
      exports.useDebugValue = function(value, formatterFn) {
        return resolveDispatcher().useDebugValue(value, formatterFn);
      };
      exports.useDeferredValue = function(value, initialValue) {
        return resolveDispatcher().useDeferredValue(value, initialValue);
      };
      exports.useEffect = function(create, deps) {
        null == create && console.warn(
          "React Hook useEffect requires an effect callback. Did you forget to pass a callback to the hook?"
        );
        return resolveDispatcher().useEffect(create, deps);
      };
      exports.useEffectEvent = function(callback) {
        return resolveDispatcher().useEffectEvent(callback);
      };
      exports.useId = function() {
        return resolveDispatcher().useId();
      };
      exports.useImperativeHandle = function(ref, create, deps) {
        return resolveDispatcher().useImperativeHandle(ref, create, deps);
      };
      exports.useInsertionEffect = function(create, deps) {
        null == create && console.warn(
          "React Hook useInsertionEffect requires an effect callback. Did you forget to pass a callback to the hook?"
        );
        return resolveDispatcher().useInsertionEffect(create, deps);
      };
      exports.useLayoutEffect = function(create, deps) {
        null == create && console.warn(
          "React Hook useLayoutEffect requires an effect callback. Did you forget to pass a callback to the hook?"
        );
        return resolveDispatcher().useLayoutEffect(create, deps);
      };
      exports.useMemo = function(create, deps) {
        return resolveDispatcher().useMemo(create, deps);
      };
      exports.useOptimistic = function(passthrough, reducer) {
        return resolveDispatcher().useOptimistic(passthrough, reducer);
      };
      exports.useReducer = function(reducer, initialArg, init) {
        return resolveDispatcher().useReducer(reducer, initialArg, init);
      };
      exports.useRef = function(initialValue) {
        return resolveDispatcher().useRef(initialValue);
      };
      exports.useState = function(initialState) {
        return resolveDispatcher().useState(initialState);
      };
      exports.useSyncExternalStore = function(subscribe, getSnapshot, getServerSnapshot) {
        return resolveDispatcher().useSyncExternalStore(
          subscribe,
          getSnapshot,
          getServerSnapshot
        );
      };
      exports.useTransition = function() {
        return resolveDispatcher().useTransition();
      };
      exports.version = "19.3.1";
      "undefined" !== typeof __REACT_DEVTOOLS_GLOBAL_HOOK__ && "function" === typeof __REACT_DEVTOOLS_GLOBAL_HOOK__.registerInternalModuleStop && __REACT_DEVTOOLS_GLOBAL_HOOK__.registerInternalModuleStop(Error());
    })();
  }
});

// ../astro-tractstack/node_modules/.pnpm/react@19.3.1/node_modules/react/index.js
var require_react = __commonJS({
  "../astro-tractstack/node_modules/.pnpm/react@19.3.1/node_modules/react/index.js"(exports, module) {
    "use strict";
    init_define_import_meta_env();
    if (process.env.NODE_ENV === "production") {
      module.exports = require_react_production();
    } else {
      module.exports = require_react_development();
    }
  }
});

// ../../projects/t8k/plans/story/fixtures/01-striping-entry.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/stores/nodes.ts
init_define_import_meta_env();

// ../astro-tractstack/node_modules/.pnpm/nanostores@1.5.5/node_modules/nanostores/index.js
init_define_import_meta_env();

// ../astro-tractstack/node_modules/.pnpm/nanostores@1.5.5/node_modules/nanostores/atom/index.js
init_define_import_meta_env();

// ../astro-tractstack/node_modules/.pnpm/nanostores@1.5.5/node_modules/nanostores/clean-stores/index.js
init_define_import_meta_env();
var clean = /* @__PURE__ */ Symbol("clean");

// ../astro-tractstack/node_modules/.pnpm/nanostores@1.5.5/node_modules/nanostores/atom/index.js
var listenerQueue = [];
var lqIndex = 0;
var batchSeen = null;
var QUEUE_ITEMS_PER_LISTENER = 4;
var nanostoresGlobal = globalThis.nanostoresGlobal ||= { epoch: 0 };
var drainQueue = () => {
  let thrown;
  let i;
  while (lqIndex < listenerQueue.length) {
    i = lqIndex;
    lqIndex += QUEUE_ITEMS_PER_LISTENER;
    let pendingStores = batchSeen?.get(listenerQueue[i]);
    if (pendingStores) {
      if (!pendingStores.has(listenerQueue[i + 1])) continue;
      pendingStores.clear();
    }
    try {
      listenerQueue[i](
        listenerQueue[i + 1].value,
        listenerQueue[i + 2],
        listenerQueue[i + 3]
      );
    } catch (e) {
      thrown = e;
    }
  }
  listenerQueue.length = lqIndex = 0;
  if (thrown) throw thrown;
};
var atom = /* @__NO_SIDE_EFFECTS__ */ (initialValue) => {
  let listeners = [];
  let $atom = {
    eq: Object.is,
    get() {
      if (!$atom.lc) {
        $atom.listen(() => {
        })();
      }
      return $atom.value;
    },
    init: initialValue,
    lc: 0,
    listen(listener) {
      $atom.lc = listeners.push(listener);
      return () => {
        batchSeen?.get(listener)?.delete($atom);
        for (let i = lqIndex; i < listenerQueue.length; ) {
          if (listenerQueue[i] === listener && listenerQueue[i + 1] === $atom) {
            listenerQueue.splice(i, QUEUE_ITEMS_PER_LISTENER);
          } else {
            i += QUEUE_ITEMS_PER_LISTENER;
          }
        }
        let index = listeners.indexOf(listener);
        if (~index) {
          listeners.splice(index, 1);
          if (!--$atom.lc) $atom.off();
        }
      };
    },
    notify(oldValue, changedKey) {
      nanostoresGlobal.epoch++;
      let runListenerQueue = !listenerQueue.length && !batchSeen;
      for (let listener of listeners) {
        if (batchSeen) {
          let pendingStores = batchSeen.get(listener);
          if (!pendingStores) {
            batchSeen.set(listener, pendingStores = /* @__PURE__ */ new Set());
          }
          if (pendingStores.has($atom)) continue;
          pendingStores.add($atom);
        }
        listenerQueue.push(
          listener,
          $atom,
          oldValue,
          batchSeen ? void 0 : changedKey
        );
      }
      if (runListenerQueue) {
        drainQueue();
      }
    },
    /* It will be called on last listener unsubscribing.
       We will redefine it in onMount and onStop. */
    off() {
    },
    set(newValue) {
      let oldValue = $atom.value;
      if (!$atom.eq(oldValue, newValue)) {
        $atom.value = newValue;
        $atom.notify(oldValue);
      }
    },
    subscribe(listener) {
      let unbind = $atom.listen(listener);
      listener($atom.value);
      return unbind;
    },
    value: initialValue
  };
  if (process.env.NODE_ENV !== "production") {
    $atom[clean] = () => {
      listeners = [];
      $atom.lc = 0;
      $atom.off();
    };
  }
  return $atom;
};

// ../astro-tractstack/node_modules/.pnpm/nanostores@1.5.5/node_modules/nanostores/lifecycle/index.js
init_define_import_meta_env();
var MOUNT = 5;
var UNMOUNT = 6;
var REVERT_MUTATION = 10;
var on = (object, listener, eventKey, mutateStore) => {
  object.events = object.events || {};
  if (!object.events[eventKey + REVERT_MUTATION]) {
    object.events[eventKey + REVERT_MUTATION] = mutateStore((eventProps) => {
      object.events[eventKey].reduceRight((event, l) => (l(event), event), {
        shared: {},
        ...eventProps
      });
    });
  }
  object.events[eventKey] = object.events[eventKey] || [];
  object.events[eventKey].push(listener);
  return () => {
    let currentListeners = object.events[eventKey];
    let index = currentListeners.indexOf(listener);
    if (~index) {
      currentListeners.splice(index, 1);
      if (!currentListeners.length) {
        object.events[eventKey + REVERT_MUTATION]();
        delete object.events[eventKey + REVERT_MUTATION];
      }
    }
  };
};
var STORE_UNMOUNT_DELAY = 1e3;
var onMount = ($store, initialize) => {
  let listener = (payload) => {
    let destroy = initialize(payload);
    if (destroy) $store.events[UNMOUNT].push(destroy);
  };
  return on($store, listener, MOUNT, (runListeners) => {
    let originListen = $store.listen;
    $store.listen = (...args) => {
      if (!$store.lc && !$store.active) {
        $store.active = true;
        runListeners();
      }
      return originListen(...args);
    };
    let originOff = $store.off;
    $store.events[UNMOUNT] = [];
    $store.off = () => {
      originOff();
      setTimeout(() => {
        if ($store.active && !$store.lc) {
          $store.active = false;
          for (let destroy of $store.events[UNMOUNT]) destroy();
          $store.events[UNMOUNT] = [];
        }
      }, STORE_UNMOUNT_DELAY);
    };
    if (process.env.NODE_ENV !== "production") {
      let originClean = $store[clean];
      $store[clean] = () => {
        for (let destroy of $store.events[UNMOUNT]) destroy();
        $store.events[UNMOUNT] = [];
        $store.active = false;
        originClean();
      };
    }
    return () => {
      $store.listen = originListen;
      $store.off = originOff;
    };
  });
};

// ../astro-tractstack/node_modules/.pnpm/nanostores@1.5.5/node_modules/nanostores/map/index.js
init_define_import_meta_env();
var map = /* @__NO_SIDE_EFFECTS__ */ (initial = {}) => {
  let $map = atom(initial);
  $map.eqKey = Object.is;
  $map.setKey = function(key, value) {
    let oldMap = $map.value;
    if (typeof value === "undefined" && key in $map.value) {
      $map.value = { ...$map.value };
      delete $map.value[key];
      $map.notify(oldMap, key);
    } else if (!$map.eqKey($map.value[key], value, key)) {
      $map.value = {
        ...$map.value,
        [key]: value
      };
      $map.notify(oldMap, key);
    }
  };
  return $map;
};

// ../astro-tractstack/node_modules/.pnpm/ulid@3.0.2/node_modules/ulid/dist/node/index.js
init_define_import_meta_env();
import crypto from "node:crypto";
var ENCODING = "0123456789ABCDEFGHJKMNPQRSTVWXYZ";
var ENCODING_LEN = 32;
var RANDOM_LEN = 16;
var TIME_LEN = 10;
var TIME_MAX = 281474976710655;
var ULIDErrorCode;
(function(ULIDErrorCode2) {
  ULIDErrorCode2["Base32IncorrectEncoding"] = "B32_ENC_INVALID";
  ULIDErrorCode2["DecodeTimeInvalidCharacter"] = "DEC_TIME_CHAR";
  ULIDErrorCode2["DecodeTimeValueMalformed"] = "DEC_TIME_MALFORMED";
  ULIDErrorCode2["EncodeTimeNegative"] = "ENC_TIME_NEG";
  ULIDErrorCode2["EncodeTimeSizeExceeded"] = "ENC_TIME_SIZE_EXCEED";
  ULIDErrorCode2["EncodeTimeValueMalformed"] = "ENC_TIME_MALFORMED";
  ULIDErrorCode2["PRNGDetectFailure"] = "PRNG_DETECT";
  ULIDErrorCode2["ULIDInvalid"] = "ULID_INVALID";
  ULIDErrorCode2["Unexpected"] = "UNEXPECTED";
  ULIDErrorCode2["UUIDInvalid"] = "UUID_INVALID";
})(ULIDErrorCode || (ULIDErrorCode = {}));
var ULIDError = class extends Error {
  constructor(errorCode, message) {
    super(`${message} (${errorCode})`);
    this.name = "ULIDError";
    this.code = errorCode;
  }
};
function randomChar(prng) {
  const randomPosition = Math.floor(prng() * ENCODING_LEN) % ENCODING_LEN;
  return ENCODING.charAt(randomPosition);
}
function detectPRNG(root) {
  const rootLookup = detectRoot();
  const globalCrypto = rootLookup && (rootLookup.crypto || rootLookup.msCrypto) || (typeof crypto !== "undefined" ? crypto : null);
  if (typeof globalCrypto?.getRandomValues === "function") {
    return () => {
      const buffer = new Uint8Array(1);
      globalCrypto.getRandomValues(buffer);
      return buffer[0] / 256;
    };
  } else if (typeof globalCrypto?.randomBytes === "function") {
    return () => globalCrypto.randomBytes(1).readUInt8() / 256;
  } else if (crypto?.randomBytes) {
    return () => crypto.randomBytes(1).readUInt8() / 256;
  }
  throw new ULIDError(ULIDErrorCode.PRNGDetectFailure, "Failed to find a reliable PRNG");
}
function detectRoot() {
  if (inWebWorker())
    return self;
  if (typeof window !== "undefined") {
    return window;
  }
  if (typeof global !== "undefined") {
    return global;
  }
  if (typeof globalThis !== "undefined") {
    return globalThis;
  }
  return null;
}
function encodeRandom(len, prng) {
  let str = "";
  for (; len > 0; len--) {
    str = randomChar(prng) + str;
  }
  return str;
}
function encodeTime(now, len = TIME_LEN) {
  if (isNaN(now)) {
    throw new ULIDError(ULIDErrorCode.EncodeTimeValueMalformed, `Time must be a number: ${now}`);
  } else if (now > TIME_MAX) {
    throw new ULIDError(ULIDErrorCode.EncodeTimeSizeExceeded, `Cannot encode a time larger than ${TIME_MAX}: ${now}`);
  } else if (now < 0) {
    throw new ULIDError(ULIDErrorCode.EncodeTimeNegative, `Time must be positive: ${now}`);
  } else if (Number.isInteger(now) === false) {
    throw new ULIDError(ULIDErrorCode.EncodeTimeValueMalformed, `Time must be an integer: ${now}`);
  }
  let mod, str = "";
  for (let currentLen = len; currentLen > 0; currentLen--) {
    mod = now % ENCODING_LEN;
    str = ENCODING.charAt(mod) + str;
    now = (now - mod) / ENCODING_LEN;
  }
  return str;
}
function inWebWorker() {
  return typeof WorkerGlobalScope !== "undefined" && self instanceof WorkerGlobalScope;
}
function ulid(seedTime, prng) {
  const currentPRNG = prng || detectPRNG();
  const seed = !seedTime || isNaN(seedTime) ? Date.now() : seedTime;
  return encodeTime(seed, TIME_LEN) + encodeRandom(RANDOM_LEN, currentPRNG);
}

// ../astro-tractstack/templates/src/utils/compositor/reduceNodesClassNames.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/compositor/tailwindClasses.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/compositor/tailwindColors.ts
init_define_import_meta_env();

// ../astro-tractstack/node_modules/.pnpm/tinycolor2@1.6.0/node_modules/tinycolor2/esm/tinycolor.js
init_define_import_meta_env();
function _typeof(obj) {
  "@babel/helpers - typeof";
  return _typeof = "function" == typeof Symbol && "symbol" == typeof Symbol.iterator ? function(obj2) {
    return typeof obj2;
  } : function(obj2) {
    return obj2 && "function" == typeof Symbol && obj2.constructor === Symbol && obj2 !== Symbol.prototype ? "symbol" : typeof obj2;
  }, _typeof(obj);
}
var trimLeft = /^\s+/;
var trimRight = /\s+$/;
function tinycolor(color, opts) {
  color = color ? color : "";
  opts = opts || {};
  if (color instanceof tinycolor) {
    return color;
  }
  if (!(this instanceof tinycolor)) {
    return new tinycolor(color, opts);
  }
  var rgb = inputToRGB(color);
  this._originalInput = color, this._r = rgb.r, this._g = rgb.g, this._b = rgb.b, this._a = rgb.a, this._roundA = Math.round(100 * this._a) / 100, this._format = opts.format || rgb.format;
  this._gradientType = opts.gradientType;
  if (this._r < 1) this._r = Math.round(this._r);
  if (this._g < 1) this._g = Math.round(this._g);
  if (this._b < 1) this._b = Math.round(this._b);
  this._ok = rgb.ok;
}
tinycolor.prototype = {
  isDark: function isDark() {
    return this.getBrightness() < 128;
  },
  isLight: function isLight() {
    return !this.isDark();
  },
  isValid: function isValid() {
    return this._ok;
  },
  getOriginalInput: function getOriginalInput() {
    return this._originalInput;
  },
  getFormat: function getFormat() {
    return this._format;
  },
  getAlpha: function getAlpha() {
    return this._a;
  },
  getBrightness: function getBrightness() {
    var rgb = this.toRgb();
    return (rgb.r * 299 + rgb.g * 587 + rgb.b * 114) / 1e3;
  },
  getLuminance: function getLuminance() {
    var rgb = this.toRgb();
    var RsRGB, GsRGB, BsRGB, R, G, B;
    RsRGB = rgb.r / 255;
    GsRGB = rgb.g / 255;
    BsRGB = rgb.b / 255;
    if (RsRGB <= 0.03928) R = RsRGB / 12.92;
    else R = Math.pow((RsRGB + 0.055) / 1.055, 2.4);
    if (GsRGB <= 0.03928) G = GsRGB / 12.92;
    else G = Math.pow((GsRGB + 0.055) / 1.055, 2.4);
    if (BsRGB <= 0.03928) B = BsRGB / 12.92;
    else B = Math.pow((BsRGB + 0.055) / 1.055, 2.4);
    return 0.2126 * R + 0.7152 * G + 0.0722 * B;
  },
  setAlpha: function setAlpha(value) {
    this._a = boundAlpha(value);
    this._roundA = Math.round(100 * this._a) / 100;
    return this;
  },
  toHsv: function toHsv() {
    var hsv = rgbToHsv(this._r, this._g, this._b);
    return {
      h: hsv.h * 360,
      s: hsv.s,
      v: hsv.v,
      a: this._a
    };
  },
  toHsvString: function toHsvString() {
    var hsv = rgbToHsv(this._r, this._g, this._b);
    var h = Math.round(hsv.h * 360), s = Math.round(hsv.s * 100), v = Math.round(hsv.v * 100);
    return this._a == 1 ? "hsv(" + h + ", " + s + "%, " + v + "%)" : "hsva(" + h + ", " + s + "%, " + v + "%, " + this._roundA + ")";
  },
  toHsl: function toHsl() {
    var hsl = rgbToHsl(this._r, this._g, this._b);
    return {
      h: hsl.h * 360,
      s: hsl.s,
      l: hsl.l,
      a: this._a
    };
  },
  toHslString: function toHslString() {
    var hsl = rgbToHsl(this._r, this._g, this._b);
    var h = Math.round(hsl.h * 360), s = Math.round(hsl.s * 100), l = Math.round(hsl.l * 100);
    return this._a == 1 ? "hsl(" + h + ", " + s + "%, " + l + "%)" : "hsla(" + h + ", " + s + "%, " + l + "%, " + this._roundA + ")";
  },
  toHex: function toHex(allow3Char) {
    return rgbToHex(this._r, this._g, this._b, allow3Char);
  },
  toHexString: function toHexString(allow3Char) {
    return "#" + this.toHex(allow3Char);
  },
  toHex8: function toHex8(allow4Char) {
    return rgbaToHex(this._r, this._g, this._b, this._a, allow4Char);
  },
  toHex8String: function toHex8String(allow4Char) {
    return "#" + this.toHex8(allow4Char);
  },
  toRgb: function toRgb() {
    return {
      r: Math.round(this._r),
      g: Math.round(this._g),
      b: Math.round(this._b),
      a: this._a
    };
  },
  toRgbString: function toRgbString() {
    return this._a == 1 ? "rgb(" + Math.round(this._r) + ", " + Math.round(this._g) + ", " + Math.round(this._b) + ")" : "rgba(" + Math.round(this._r) + ", " + Math.round(this._g) + ", " + Math.round(this._b) + ", " + this._roundA + ")";
  },
  toPercentageRgb: function toPercentageRgb() {
    return {
      r: Math.round(bound01(this._r, 255) * 100) + "%",
      g: Math.round(bound01(this._g, 255) * 100) + "%",
      b: Math.round(bound01(this._b, 255) * 100) + "%",
      a: this._a
    };
  },
  toPercentageRgbString: function toPercentageRgbString() {
    return this._a == 1 ? "rgb(" + Math.round(bound01(this._r, 255) * 100) + "%, " + Math.round(bound01(this._g, 255) * 100) + "%, " + Math.round(bound01(this._b, 255) * 100) + "%)" : "rgba(" + Math.round(bound01(this._r, 255) * 100) + "%, " + Math.round(bound01(this._g, 255) * 100) + "%, " + Math.round(bound01(this._b, 255) * 100) + "%, " + this._roundA + ")";
  },
  toName: function toName() {
    if (this._a === 0) {
      return "transparent";
    }
    if (this._a < 1) {
      return false;
    }
    return hexNames[rgbToHex(this._r, this._g, this._b, true)] || false;
  },
  toFilter: function toFilter(secondColor) {
    var hex8String = "#" + rgbaToArgbHex(this._r, this._g, this._b, this._a);
    var secondHex8String = hex8String;
    var gradientType = this._gradientType ? "GradientType = 1, " : "";
    if (secondColor) {
      var s = tinycolor(secondColor);
      secondHex8String = "#" + rgbaToArgbHex(s._r, s._g, s._b, s._a);
    }
    return "progid:DXImageTransform.Microsoft.gradient(" + gradientType + "startColorstr=" + hex8String + ",endColorstr=" + secondHex8String + ")";
  },
  toString: function toString(format) {
    var formatSet = !!format;
    format = format || this._format;
    var formattedString = false;
    var hasAlpha = this._a < 1 && this._a >= 0;
    var needsAlphaFormat = !formatSet && hasAlpha && (format === "hex" || format === "hex6" || format === "hex3" || format === "hex4" || format === "hex8" || format === "name");
    if (needsAlphaFormat) {
      if (format === "name" && this._a === 0) {
        return this.toName();
      }
      return this.toRgbString();
    }
    if (format === "rgb") {
      formattedString = this.toRgbString();
    }
    if (format === "prgb") {
      formattedString = this.toPercentageRgbString();
    }
    if (format === "hex" || format === "hex6") {
      formattedString = this.toHexString();
    }
    if (format === "hex3") {
      formattedString = this.toHexString(true);
    }
    if (format === "hex4") {
      formattedString = this.toHex8String(true);
    }
    if (format === "hex8") {
      formattedString = this.toHex8String();
    }
    if (format === "name") {
      formattedString = this.toName();
    }
    if (format === "hsl") {
      formattedString = this.toHslString();
    }
    if (format === "hsv") {
      formattedString = this.toHsvString();
    }
    return formattedString || this.toHexString();
  },
  clone: function clone() {
    return tinycolor(this.toString());
  },
  _applyModification: function _applyModification(fn, args) {
    var color = fn.apply(null, [this].concat([].slice.call(args)));
    this._r = color._r;
    this._g = color._g;
    this._b = color._b;
    this.setAlpha(color._a);
    return this;
  },
  lighten: function lighten() {
    return this._applyModification(_lighten, arguments);
  },
  brighten: function brighten() {
    return this._applyModification(_brighten, arguments);
  },
  darken: function darken() {
    return this._applyModification(_darken, arguments);
  },
  desaturate: function desaturate() {
    return this._applyModification(_desaturate, arguments);
  },
  saturate: function saturate() {
    return this._applyModification(_saturate, arguments);
  },
  greyscale: function greyscale() {
    return this._applyModification(_greyscale, arguments);
  },
  spin: function spin() {
    return this._applyModification(_spin, arguments);
  },
  _applyCombination: function _applyCombination(fn, args) {
    return fn.apply(null, [this].concat([].slice.call(args)));
  },
  analogous: function analogous() {
    return this._applyCombination(_analogous, arguments);
  },
  complement: function complement() {
    return this._applyCombination(_complement, arguments);
  },
  monochromatic: function monochromatic() {
    return this._applyCombination(_monochromatic, arguments);
  },
  splitcomplement: function splitcomplement() {
    return this._applyCombination(_splitcomplement, arguments);
  },
  // Disabled until https://github.com/bgrins/TinyColor/issues/254
  // polyad: function (number) {
  //   return this._applyCombination(polyad, [number]);
  // },
  triad: function triad() {
    return this._applyCombination(polyad, [3]);
  },
  tetrad: function tetrad() {
    return this._applyCombination(polyad, [4]);
  }
};
tinycolor.fromRatio = function(color, opts) {
  if (_typeof(color) == "object") {
    var newColor = {};
    for (var i in color) {
      if (color.hasOwnProperty(i)) {
        if (i === "a") {
          newColor[i] = color[i];
        } else {
          newColor[i] = convertToPercentage(color[i]);
        }
      }
    }
    color = newColor;
  }
  return tinycolor(color, opts);
};
function inputToRGB(color) {
  var rgb = {
    r: 0,
    g: 0,
    b: 0
  };
  var a = 1;
  var s = null;
  var v = null;
  var l = null;
  var ok = false;
  var format = false;
  if (typeof color == "string") {
    color = stringInputToObject(color);
  }
  if (_typeof(color) == "object") {
    if (isValidCSSUnit(color.r) && isValidCSSUnit(color.g) && isValidCSSUnit(color.b)) {
      rgb = rgbToRgb(color.r, color.g, color.b);
      ok = true;
      format = String(color.r).substr(-1) === "%" ? "prgb" : "rgb";
    } else if (isValidCSSUnit(color.h) && isValidCSSUnit(color.s) && isValidCSSUnit(color.v)) {
      s = convertToPercentage(color.s);
      v = convertToPercentage(color.v);
      rgb = hsvToRgb(color.h, s, v);
      ok = true;
      format = "hsv";
    } else if (isValidCSSUnit(color.h) && isValidCSSUnit(color.s) && isValidCSSUnit(color.l)) {
      s = convertToPercentage(color.s);
      l = convertToPercentage(color.l);
      rgb = hslToRgb(color.h, s, l);
      ok = true;
      format = "hsl";
    }
    if (color.hasOwnProperty("a")) {
      a = color.a;
    }
  }
  a = boundAlpha(a);
  return {
    ok,
    format: color.format || format,
    r: Math.min(255, Math.max(rgb.r, 0)),
    g: Math.min(255, Math.max(rgb.g, 0)),
    b: Math.min(255, Math.max(rgb.b, 0)),
    a
  };
}
function rgbToRgb(r, g, b) {
  return {
    r: bound01(r, 255) * 255,
    g: bound01(g, 255) * 255,
    b: bound01(b, 255) * 255
  };
}
function rgbToHsl(r, g, b) {
  r = bound01(r, 255);
  g = bound01(g, 255);
  b = bound01(b, 255);
  var max = Math.max(r, g, b), min = Math.min(r, g, b);
  var h, s, l = (max + min) / 2;
  if (max == min) {
    h = s = 0;
  } else {
    var d = max - min;
    s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
    switch (max) {
      case r:
        h = (g - b) / d + (g < b ? 6 : 0);
        break;
      case g:
        h = (b - r) / d + 2;
        break;
      case b:
        h = (r - g) / d + 4;
        break;
    }
    h /= 6;
  }
  return {
    h,
    s,
    l
  };
}
function hslToRgb(h, s, l) {
  var r, g, b;
  h = bound01(h, 360);
  s = bound01(s, 100);
  l = bound01(l, 100);
  function hue2rgb(p2, q2, t) {
    if (t < 0) t += 1;
    if (t > 1) t -= 1;
    if (t < 1 / 6) return p2 + (q2 - p2) * 6 * t;
    if (t < 1 / 2) return q2;
    if (t < 2 / 3) return p2 + (q2 - p2) * (2 / 3 - t) * 6;
    return p2;
  }
  if (s === 0) {
    r = g = b = l;
  } else {
    var q = l < 0.5 ? l * (1 + s) : l + s - l * s;
    var p = 2 * l - q;
    r = hue2rgb(p, q, h + 1 / 3);
    g = hue2rgb(p, q, h);
    b = hue2rgb(p, q, h - 1 / 3);
  }
  return {
    r: r * 255,
    g: g * 255,
    b: b * 255
  };
}
function rgbToHsv(r, g, b) {
  r = bound01(r, 255);
  g = bound01(g, 255);
  b = bound01(b, 255);
  var max = Math.max(r, g, b), min = Math.min(r, g, b);
  var h, s, v = max;
  var d = max - min;
  s = max === 0 ? 0 : d / max;
  if (max == min) {
    h = 0;
  } else {
    switch (max) {
      case r:
        h = (g - b) / d + (g < b ? 6 : 0);
        break;
      case g:
        h = (b - r) / d + 2;
        break;
      case b:
        h = (r - g) / d + 4;
        break;
    }
    h /= 6;
  }
  return {
    h,
    s,
    v
  };
}
function hsvToRgb(h, s, v) {
  h = bound01(h, 360) * 6;
  s = bound01(s, 100);
  v = bound01(v, 100);
  var i = Math.floor(h), f = h - i, p = v * (1 - s), q = v * (1 - f * s), t = v * (1 - (1 - f) * s), mod = i % 6, r = [v, q, p, p, t, v][mod], g = [t, v, v, q, p, p][mod], b = [p, p, t, v, v, q][mod];
  return {
    r: r * 255,
    g: g * 255,
    b: b * 255
  };
}
function rgbToHex(r, g, b, allow3Char) {
  var hex = [pad2(Math.round(r).toString(16)), pad2(Math.round(g).toString(16)), pad2(Math.round(b).toString(16))];
  if (allow3Char && hex[0].charAt(0) == hex[0].charAt(1) && hex[1].charAt(0) == hex[1].charAt(1) && hex[2].charAt(0) == hex[2].charAt(1)) {
    return hex[0].charAt(0) + hex[1].charAt(0) + hex[2].charAt(0);
  }
  return hex.join("");
}
function rgbaToHex(r, g, b, a, allow4Char) {
  var hex = [pad2(Math.round(r).toString(16)), pad2(Math.round(g).toString(16)), pad2(Math.round(b).toString(16)), pad2(convertDecimalToHex(a))];
  if (allow4Char && hex[0].charAt(0) == hex[0].charAt(1) && hex[1].charAt(0) == hex[1].charAt(1) && hex[2].charAt(0) == hex[2].charAt(1) && hex[3].charAt(0) == hex[3].charAt(1)) {
    return hex[0].charAt(0) + hex[1].charAt(0) + hex[2].charAt(0) + hex[3].charAt(0);
  }
  return hex.join("");
}
function rgbaToArgbHex(r, g, b, a) {
  var hex = [pad2(convertDecimalToHex(a)), pad2(Math.round(r).toString(16)), pad2(Math.round(g).toString(16)), pad2(Math.round(b).toString(16))];
  return hex.join("");
}
tinycolor.equals = function(color1, color2) {
  if (!color1 || !color2) return false;
  return tinycolor(color1).toRgbString() == tinycolor(color2).toRgbString();
};
tinycolor.random = function() {
  return tinycolor.fromRatio({
    r: Math.random(),
    g: Math.random(),
    b: Math.random()
  });
};
function _desaturate(color, amount) {
  amount = amount === 0 ? 0 : amount || 10;
  var hsl = tinycolor(color).toHsl();
  hsl.s -= amount / 100;
  hsl.s = clamp01(hsl.s);
  return tinycolor(hsl);
}
function _saturate(color, amount) {
  amount = amount === 0 ? 0 : amount || 10;
  var hsl = tinycolor(color).toHsl();
  hsl.s += amount / 100;
  hsl.s = clamp01(hsl.s);
  return tinycolor(hsl);
}
function _greyscale(color) {
  return tinycolor(color).desaturate(100);
}
function _lighten(color, amount) {
  amount = amount === 0 ? 0 : amount || 10;
  var hsl = tinycolor(color).toHsl();
  hsl.l += amount / 100;
  hsl.l = clamp01(hsl.l);
  return tinycolor(hsl);
}
function _brighten(color, amount) {
  amount = amount === 0 ? 0 : amount || 10;
  var rgb = tinycolor(color).toRgb();
  rgb.r = Math.max(0, Math.min(255, rgb.r - Math.round(255 * -(amount / 100))));
  rgb.g = Math.max(0, Math.min(255, rgb.g - Math.round(255 * -(amount / 100))));
  rgb.b = Math.max(0, Math.min(255, rgb.b - Math.round(255 * -(amount / 100))));
  return tinycolor(rgb);
}
function _darken(color, amount) {
  amount = amount === 0 ? 0 : amount || 10;
  var hsl = tinycolor(color).toHsl();
  hsl.l -= amount / 100;
  hsl.l = clamp01(hsl.l);
  return tinycolor(hsl);
}
function _spin(color, amount) {
  var hsl = tinycolor(color).toHsl();
  var hue = (hsl.h + amount) % 360;
  hsl.h = hue < 0 ? 360 + hue : hue;
  return tinycolor(hsl);
}
function _complement(color) {
  var hsl = tinycolor(color).toHsl();
  hsl.h = (hsl.h + 180) % 360;
  return tinycolor(hsl);
}
function polyad(color, number) {
  if (isNaN(number) || number <= 0) {
    throw new Error("Argument to polyad must be a positive number");
  }
  var hsl = tinycolor(color).toHsl();
  var result = [tinycolor(color)];
  var step = 360 / number;
  for (var i = 1; i < number; i++) {
    result.push(tinycolor({
      h: (hsl.h + i * step) % 360,
      s: hsl.s,
      l: hsl.l
    }));
  }
  return result;
}
function _splitcomplement(color) {
  var hsl = tinycolor(color).toHsl();
  var h = hsl.h;
  return [tinycolor(color), tinycolor({
    h: (h + 72) % 360,
    s: hsl.s,
    l: hsl.l
  }), tinycolor({
    h: (h + 216) % 360,
    s: hsl.s,
    l: hsl.l
  })];
}
function _analogous(color, results, slices) {
  results = results || 6;
  slices = slices || 30;
  var hsl = tinycolor(color).toHsl();
  var part = 360 / slices;
  var ret = [tinycolor(color)];
  for (hsl.h = (hsl.h - (part * results >> 1) + 720) % 360; --results; ) {
    hsl.h = (hsl.h + part) % 360;
    ret.push(tinycolor(hsl));
  }
  return ret;
}
function _monochromatic(color, results) {
  results = results || 6;
  var hsv = tinycolor(color).toHsv();
  var h = hsv.h, s = hsv.s, v = hsv.v;
  var ret = [];
  var modification = 1 / results;
  while (results--) {
    ret.push(tinycolor({
      h,
      s,
      v
    }));
    v = (v + modification) % 1;
  }
  return ret;
}
tinycolor.mix = function(color1, color2, amount) {
  amount = amount === 0 ? 0 : amount || 50;
  var rgb1 = tinycolor(color1).toRgb();
  var rgb2 = tinycolor(color2).toRgb();
  var p = amount / 100;
  var rgba = {
    r: (rgb2.r - rgb1.r) * p + rgb1.r,
    g: (rgb2.g - rgb1.g) * p + rgb1.g,
    b: (rgb2.b - rgb1.b) * p + rgb1.b,
    a: (rgb2.a - rgb1.a) * p + rgb1.a
  };
  return tinycolor(rgba);
};
tinycolor.readability = function(color1, color2) {
  var c1 = tinycolor(color1);
  var c2 = tinycolor(color2);
  return (Math.max(c1.getLuminance(), c2.getLuminance()) + 0.05) / (Math.min(c1.getLuminance(), c2.getLuminance()) + 0.05);
};
tinycolor.isReadable = function(color1, color2, wcag2) {
  var readability = tinycolor.readability(color1, color2);
  var wcag2Parms, out;
  out = false;
  wcag2Parms = validateWCAG2Parms(wcag2);
  switch (wcag2Parms.level + wcag2Parms.size) {
    case "AAsmall":
    case "AAAlarge":
      out = readability >= 4.5;
      break;
    case "AAlarge":
      out = readability >= 3;
      break;
    case "AAAsmall":
      out = readability >= 7;
      break;
  }
  return out;
};
tinycolor.mostReadable = function(baseColor, colorList, args) {
  var bestColor = null;
  var bestScore = 0;
  var readability;
  var includeFallbackColors, level, size;
  args = args || {};
  includeFallbackColors = args.includeFallbackColors;
  level = args.level;
  size = args.size;
  for (var i = 0; i < colorList.length; i++) {
    readability = tinycolor.readability(baseColor, colorList[i]);
    if (readability > bestScore) {
      bestScore = readability;
      bestColor = tinycolor(colorList[i]);
    }
  }
  if (tinycolor.isReadable(baseColor, bestColor, {
    level,
    size
  }) || !includeFallbackColors) {
    return bestColor;
  } else {
    args.includeFallbackColors = false;
    return tinycolor.mostReadable(baseColor, ["#fff", "#000"], args);
  }
};
var names = tinycolor.names = {
  aliceblue: "f0f8ff",
  antiquewhite: "faebd7",
  aqua: "0ff",
  aquamarine: "7fffd4",
  azure: "f0ffff",
  beige: "f5f5dc",
  bisque: "ffe4c4",
  black: "000",
  blanchedalmond: "ffebcd",
  blue: "00f",
  blueviolet: "8a2be2",
  brown: "a52a2a",
  burlywood: "deb887",
  burntsienna: "ea7e5d",
  cadetblue: "5f9ea0",
  chartreuse: "7fff00",
  chocolate: "d2691e",
  coral: "ff7f50",
  cornflowerblue: "6495ed",
  cornsilk: "fff8dc",
  crimson: "dc143c",
  cyan: "0ff",
  darkblue: "00008b",
  darkcyan: "008b8b",
  darkgoldenrod: "b8860b",
  darkgray: "a9a9a9",
  darkgreen: "006400",
  darkgrey: "a9a9a9",
  darkkhaki: "bdb76b",
  darkmagenta: "8b008b",
  darkolivegreen: "556b2f",
  darkorange: "ff8c00",
  darkorchid: "9932cc",
  darkred: "8b0000",
  darksalmon: "e9967a",
  darkseagreen: "8fbc8f",
  darkslateblue: "483d8b",
  darkslategray: "2f4f4f",
  darkslategrey: "2f4f4f",
  darkturquoise: "00ced1",
  darkviolet: "9400d3",
  deeppink: "ff1493",
  deepskyblue: "00bfff",
  dimgray: "696969",
  dimgrey: "696969",
  dodgerblue: "1e90ff",
  firebrick: "b22222",
  floralwhite: "fffaf0",
  forestgreen: "228b22",
  fuchsia: "f0f",
  gainsboro: "dcdcdc",
  ghostwhite: "f8f8ff",
  gold: "ffd700",
  goldenrod: "daa520",
  gray: "808080",
  green: "008000",
  greenyellow: "adff2f",
  grey: "808080",
  honeydew: "f0fff0",
  hotpink: "ff69b4",
  indianred: "cd5c5c",
  indigo: "4b0082",
  ivory: "fffff0",
  khaki: "f0e68c",
  lavender: "e6e6fa",
  lavenderblush: "fff0f5",
  lawngreen: "7cfc00",
  lemonchiffon: "fffacd",
  lightblue: "add8e6",
  lightcoral: "f08080",
  lightcyan: "e0ffff",
  lightgoldenrodyellow: "fafad2",
  lightgray: "d3d3d3",
  lightgreen: "90ee90",
  lightgrey: "d3d3d3",
  lightpink: "ffb6c1",
  lightsalmon: "ffa07a",
  lightseagreen: "20b2aa",
  lightskyblue: "87cefa",
  lightslategray: "789",
  lightslategrey: "789",
  lightsteelblue: "b0c4de",
  lightyellow: "ffffe0",
  lime: "0f0",
  limegreen: "32cd32",
  linen: "faf0e6",
  magenta: "f0f",
  maroon: "800000",
  mediumaquamarine: "66cdaa",
  mediumblue: "0000cd",
  mediumorchid: "ba55d3",
  mediumpurple: "9370db",
  mediumseagreen: "3cb371",
  mediumslateblue: "7b68ee",
  mediumspringgreen: "00fa9a",
  mediumturquoise: "48d1cc",
  mediumvioletred: "c71585",
  midnightblue: "191970",
  mintcream: "f5fffa",
  mistyrose: "ffe4e1",
  moccasin: "ffe4b5",
  navajowhite: "ffdead",
  navy: "000080",
  oldlace: "fdf5e6",
  olive: "808000",
  olivedrab: "6b8e23",
  orange: "ffa500",
  orangered: "ff4500",
  orchid: "da70d6",
  palegoldenrod: "eee8aa",
  palegreen: "98fb98",
  paleturquoise: "afeeee",
  palevioletred: "db7093",
  papayawhip: "ffefd5",
  peachpuff: "ffdab9",
  peru: "cd853f",
  pink: "ffc0cb",
  plum: "dda0dd",
  powderblue: "b0e0e6",
  purple: "800080",
  rebeccapurple: "663399",
  red: "f00",
  rosybrown: "bc8f8f",
  royalblue: "4169e1",
  saddlebrown: "8b4513",
  salmon: "fa8072",
  sandybrown: "f4a460",
  seagreen: "2e8b57",
  seashell: "fff5ee",
  sienna: "a0522d",
  silver: "c0c0c0",
  skyblue: "87ceeb",
  slateblue: "6a5acd",
  slategray: "708090",
  slategrey: "708090",
  snow: "fffafa",
  springgreen: "00ff7f",
  steelblue: "4682b4",
  tan: "d2b48c",
  teal: "008080",
  thistle: "d8bfd8",
  tomato: "ff6347",
  turquoise: "40e0d0",
  violet: "ee82ee",
  wheat: "f5deb3",
  white: "fff",
  whitesmoke: "f5f5f5",
  yellow: "ff0",
  yellowgreen: "9acd32"
};
var hexNames = tinycolor.hexNames = flip(names);
function flip(o) {
  var flipped = {};
  for (var i in o) {
    if (o.hasOwnProperty(i)) {
      flipped[o[i]] = i;
    }
  }
  return flipped;
}
function boundAlpha(a) {
  a = parseFloat(a);
  if (isNaN(a) || a < 0 || a > 1) {
    a = 1;
  }
  return a;
}
function bound01(n, max) {
  if (isOnePointZero(n)) n = "100%";
  var processPercent = isPercentage(n);
  n = Math.min(max, Math.max(0, parseFloat(n)));
  if (processPercent) {
    n = parseInt(n * max, 10) / 100;
  }
  if (Math.abs(n - max) < 1e-6) {
    return 1;
  }
  return n % max / parseFloat(max);
}
function clamp01(val) {
  return Math.min(1, Math.max(0, val));
}
function parseIntFromHex(val) {
  return parseInt(val, 16);
}
function isOnePointZero(n) {
  return typeof n == "string" && n.indexOf(".") != -1 && parseFloat(n) === 1;
}
function isPercentage(n) {
  return typeof n === "string" && n.indexOf("%") != -1;
}
function pad2(c) {
  return c.length == 1 ? "0" + c : "" + c;
}
function convertToPercentage(n) {
  if (n <= 1) {
    n = n * 100 + "%";
  }
  return n;
}
function convertDecimalToHex(d) {
  return Math.round(parseFloat(d) * 255).toString(16);
}
function convertHexToDecimal(h) {
  return parseIntFromHex(h) / 255;
}
var matchers = (function() {
  var CSS_INTEGER = "[-\\+]?\\d+%?";
  var CSS_NUMBER = "[-\\+]?\\d*\\.\\d+%?";
  var CSS_UNIT = "(?:" + CSS_NUMBER + ")|(?:" + CSS_INTEGER + ")";
  var PERMISSIVE_MATCH3 = "[\\s|\\(]+(" + CSS_UNIT + ")[,|\\s]+(" + CSS_UNIT + ")[,|\\s]+(" + CSS_UNIT + ")\\s*\\)?";
  var PERMISSIVE_MATCH4 = "[\\s|\\(]+(" + CSS_UNIT + ")[,|\\s]+(" + CSS_UNIT + ")[,|\\s]+(" + CSS_UNIT + ")[,|\\s]+(" + CSS_UNIT + ")\\s*\\)?";
  return {
    CSS_UNIT: new RegExp(CSS_UNIT),
    rgb: new RegExp("rgb" + PERMISSIVE_MATCH3),
    rgba: new RegExp("rgba" + PERMISSIVE_MATCH4),
    hsl: new RegExp("hsl" + PERMISSIVE_MATCH3),
    hsla: new RegExp("hsla" + PERMISSIVE_MATCH4),
    hsv: new RegExp("hsv" + PERMISSIVE_MATCH3),
    hsva: new RegExp("hsva" + PERMISSIVE_MATCH4),
    hex3: /^#?([0-9a-fA-F]{1})([0-9a-fA-F]{1})([0-9a-fA-F]{1})$/,
    hex6: /^#?([0-9a-fA-F]{2})([0-9a-fA-F]{2})([0-9a-fA-F]{2})$/,
    hex4: /^#?([0-9a-fA-F]{1})([0-9a-fA-F]{1})([0-9a-fA-F]{1})([0-9a-fA-F]{1})$/,
    hex8: /^#?([0-9a-fA-F]{2})([0-9a-fA-F]{2})([0-9a-fA-F]{2})([0-9a-fA-F]{2})$/
  };
})();
function isValidCSSUnit(color) {
  return !!matchers.CSS_UNIT.exec(color);
}
function stringInputToObject(color) {
  color = color.replace(trimLeft, "").replace(trimRight, "").toLowerCase();
  var named = false;
  if (names[color]) {
    color = names[color];
    named = true;
  } else if (color == "transparent") {
    return {
      r: 0,
      g: 0,
      b: 0,
      a: 0,
      format: "name"
    };
  }
  var match;
  if (match = matchers.rgb.exec(color)) {
    return {
      r: match[1],
      g: match[2],
      b: match[3]
    };
  }
  if (match = matchers.rgba.exec(color)) {
    return {
      r: match[1],
      g: match[2],
      b: match[3],
      a: match[4]
    };
  }
  if (match = matchers.hsl.exec(color)) {
    return {
      h: match[1],
      s: match[2],
      l: match[3]
    };
  }
  if (match = matchers.hsla.exec(color)) {
    return {
      h: match[1],
      s: match[2],
      l: match[3],
      a: match[4]
    };
  }
  if (match = matchers.hsv.exec(color)) {
    return {
      h: match[1],
      s: match[2],
      v: match[3]
    };
  }
  if (match = matchers.hsva.exec(color)) {
    return {
      h: match[1],
      s: match[2],
      v: match[3],
      a: match[4]
    };
  }
  if (match = matchers.hex8.exec(color)) {
    return {
      r: parseIntFromHex(match[1]),
      g: parseIntFromHex(match[2]),
      b: parseIntFromHex(match[3]),
      a: convertHexToDecimal(match[4]),
      format: named ? "name" : "hex8"
    };
  }
  if (match = matchers.hex6.exec(color)) {
    return {
      r: parseIntFromHex(match[1]),
      g: parseIntFromHex(match[2]),
      b: parseIntFromHex(match[3]),
      format: named ? "name" : "hex"
    };
  }
  if (match = matchers.hex4.exec(color)) {
    return {
      r: parseIntFromHex(match[1] + "" + match[1]),
      g: parseIntFromHex(match[2] + "" + match[2]),
      b: parseIntFromHex(match[3] + "" + match[3]),
      a: convertHexToDecimal(match[4] + "" + match[4]),
      format: named ? "name" : "hex8"
    };
  }
  if (match = matchers.hex3.exec(color)) {
    return {
      r: parseIntFromHex(match[1] + "" + match[1]),
      g: parseIntFromHex(match[2] + "" + match[2]),
      b: parseIntFromHex(match[3] + "" + match[3]),
      format: named ? "name" : "hex"
    };
  }
  return false;
}
function validateWCAG2Parms(parms) {
  var level, size;
  parms = parms || {
    level: "AA",
    size: "small"
  };
  level = (parms.level || "AA").toUpperCase();
  size = (parms.size || "small").toLowerCase();
  if (level !== "AA" && level !== "AAA") {
    level = "AA";
  }
  if (size !== "small" && size !== "large") {
    size = "small";
  }
  return {
    level,
    size
  };
}

// ../astro-tractstack/templates/src/constants/tailwindColors.json
var tailwindColors_default = {
  defaultColors: [
    "#10120d",
    "#fcfcfc",
    "#f58333",
    "#c8df8c",
    "#293f58",
    "#a7b1b7",
    "#393d34",
    "#e3e3e3"
  ],
  customColors: {
    mywhite: "#fcfcfc",
    myoffwhite: "#e3e3e3",
    mylightgrey: "#a7b1b7",
    myblue: "#293f58",
    mygreen: "#c8df8c",
    myorange: "#f58333",
    mydarkgrey: "#393d34",
    myblack: "#10120d",
    black: "#000000",
    white: "#ffffff",
    "brand-1": "var(--brand-1)",
    "brand-2": "var(--brand-2)",
    "brand-3": "var(--brand-3)",
    "brand-4": "var(--brand-4)",
    "brand-5": "var(--brand-5)",
    "brand-6": "var(--brand-6)",
    "brand-7": "var(--brand-7)",
    "brand-8": "var(--brand-8)"
  },
  tailwindColors: {
    slate: [
      "#f8fafc",
      "#f1f5f9",
      "#e2e8f0",
      "#cbd5e1",
      "#94a3b8",
      "#64748b",
      "#475569",
      "#334155",
      "#1e293b",
      "#0f172a",
      "#020617"
    ],
    gray: [
      "#f9fafb",
      "#f3f4f6",
      "#e5e7eb",
      "#d1d5db",
      "#9ca3af",
      "#6b7280",
      "#4b5563",
      "#374151",
      "#1f2937",
      "#111827",
      "#030712"
    ],
    zinc: [
      "#fafafa",
      "#f4f4f5",
      "#e4e4e7",
      "#d4d4d8",
      "#a1a1aa",
      "#71717a",
      "#52525b",
      "#3f3f46",
      "#27272a",
      "#18181b",
      "#09090b"
    ],
    neutral: [
      "#fafafa",
      "#f5f5f5",
      "#e5e5e5",
      "#d4d4d4",
      "#a3a3a3",
      "#737373",
      "#525252",
      "#404040",
      "#262626",
      "#171717",
      "#0a0a0a"
    ],
    stone: [
      "#fafaf9",
      "#f5f5f4",
      "#e7e5e4",
      "#d6d3d1",
      "#a8a29e",
      "#78716c",
      "#57534e",
      "#44403c",
      "#292524",
      "#1c1917",
      "#0c0a09"
    ],
    red: [
      "#fef2f2",
      "#fee2e2",
      "#fecaca",
      "#fca5a5",
      "#f87171",
      "#ef4444",
      "#dc2626",
      "#b91c1c",
      "#991b1b",
      "#7f1d1d",
      "#450a0a"
    ],
    orange: [
      "#fff7ed",
      "#ffedd5",
      "#fed7aa",
      "#fdba74",
      "#fb923c",
      "#f97316",
      "#ea580c",
      "#c2410c",
      "#9a3412",
      "#7c2d12",
      "#431407"
    ],
    amber: [
      "#fffbeb",
      "#fef3c7",
      "#fde68a",
      "#fcd34d",
      "#fbbf24",
      "#f59e0b",
      "#d97706",
      "#b45309",
      "#92400e",
      "#78350f",
      "#451a03"
    ],
    yellow: [
      "#fefce8",
      "#fef9c3",
      "#fef08a",
      "#fde047",
      "#facc15",
      "#eab308",
      "#ca8a04",
      "#a16207",
      "#854d0e",
      "#713f12",
      "#422006"
    ],
    lime: [
      "#f7fee7",
      "#ecfccb",
      "#d9f99d",
      "#bef264",
      "#a3e635",
      "#84cc16",
      "#65a30d",
      "#4d7c0f",
      "#3f6212",
      "#365314",
      "#1a2e05"
    ],
    green: [
      "#f0fdf4",
      "#dcfce7",
      "#bbf7d0",
      "#86efac",
      "#4ade80",
      "#22c55e",
      "#16a34a",
      "#15803d",
      "#166534",
      "#14532d",
      "#052e16"
    ],
    emerald: [
      "#ecfdf5",
      "#d1fae5",
      "#a7f3d0",
      "#6ee7b7",
      "#34d399",
      "#10b981",
      "#059669",
      "#047857",
      "#065f46",
      "#064e3b",
      "#022c22"
    ],
    teal: [
      "#f0fdfa",
      "#ccfbf1",
      "#99f6e4",
      "#5eead4",
      "#2dd4bf",
      "#14b8a6",
      "#0d9488",
      "#0f766e",
      "#115e59",
      "#134e4a",
      "#042f2e"
    ],
    cyan: [
      "#ecfeff",
      "#cffafe",
      "#a5f3fc",
      "#67e8f9",
      "#22d3ee",
      "#06b6d4",
      "#0891b2",
      "#0e7490",
      "#155e75",
      "#164e63",
      "#083344"
    ],
    sky: [
      "#f0f9ff",
      "#e0f2fe",
      "#bae6fd",
      "#7dd3fc",
      "#38bdf8",
      "#0ea5e9",
      "#0284c7",
      "#0369a1",
      "#075985",
      "#0c4a6e",
      "#082f49"
    ],
    blue: [
      "#eff6ff",
      "#dbeafe",
      "#bfdbfe",
      "#93c5fd",
      "#60a5fa",
      "#3b82f6",
      "#2563eb",
      "#1d4ed8",
      "#1e40af",
      "#1e3a8a",
      "#172554"
    ],
    indigo: [
      "#eef2ff",
      "#e0e7ff",
      "#c7d2fe",
      "#a5b4fc",
      "#818cf8",
      "#6366f1",
      "#4f46e5",
      "#4338ca",
      "#3730a3",
      "#312e81",
      "#1e1b4b"
    ],
    violet: [
      "#f5f3ff",
      "#ede9fe",
      "#ddd6fe",
      "#c4b5fd",
      "#a78bfa",
      "#8b5cf6",
      "#7c3aed",
      "#6d28d9",
      "#5b21b6",
      "#4c1d95",
      "#2e1065"
    ],
    purple: [
      "#faf5ff",
      "#f3e8ff",
      "#e9d5ff",
      "#d8b4fe",
      "#c084fc",
      "#a855f7",
      "#9333ea",
      "#7e22ce",
      "#6b21a8",
      "#581c87",
      "#3b0764"
    ],
    fuchsia: [
      "#fdf4ff",
      "#fae8ff",
      "#f5d0fe",
      "#f0abfc",
      "#e879f9",
      "#d946ef",
      "#c026d3",
      "#a21caf",
      "#86198f",
      "#701a75",
      "#4a044e"
    ],
    pink: [
      "#fdf2f8",
      "#fce7f3",
      "#fbcfe8",
      "#f9a8d4",
      "#f472b6",
      "#ec4899",
      "#db2777",
      "#be185d",
      "#9d174d",
      "#831843",
      "#500724"
    ],
    rose: [
      "#fff1f2",
      "#ffe4e6",
      "#fecdd3",
      "#fda4af",
      "#fb7185",
      "#f43f5e",
      "#e11d48",
      "#be123c",
      "#9f1239",
      "#881337",
      "#4c0519"
    ]
  },
  colorStyles: [
    "textCOLOR",
    "bgCOLOR",
    "textDECORATIONCOLOR",
    "accentCOLOR",
    "borderCOLOR",
    "divideCOLOR",
    "outlineCOLOR",
    "ringCOLOR",
    "ringOffsetCOLOR",
    "fill",
    "strokeCOLOR",
    "placeholderCOLOR",
    "boxShadowCOLOR",
    "bgColour",
    "textDECORATIONCOLOUR",
    "borderCOLOUR",
    "divideCOLOUR",
    "outlineCOLOUR",
    "ringCOLOUR",
    "ringOffsetCOLOUR",
    "placeholderCOLOUR",
    "boxShadowCOLOUR"
  ]
};

// ../astro-tractstack/templates/src/constants/brandThemes.ts
init_define_import_meta_env();
var THEME_PRESETS = {
  Default: [
    "10120d",
    "fcfcfc",
    "f58333",
    "c8df8c",
    "293f58",
    "a7b1b7",
    "393d34",
    "e3e3e3"
  ],
  Monet: [
    "0f1912",
    "f6f4f3",
    "cfae97",
    "ded2c3",
    "24423c",
    "a8cd20",
    "452a3d",
    "f3f5f6"
  ],
  Dali: [
    "150c02",
    "fffef9",
    "fef6d1",
    "e2e5d4",
    "4b3703",
    "dddcca",
    "382c0d",
    "fefcee"
  ],
  Hiphop: [
    "0d0d09",
    "faf7f3",
    "ffd201",
    "a3bfd4",
    "39304d",
    "f6e5ce",
    "3c2a25",
    "f0e7d5"
  ],
  Grey: [
    "101010",
    "f0f0f0",
    "888888",
    "aaaaaa",
    "333333",
    "bbbbbb",
    "444444",
    "dddddd"
  ]
};
Object.entries(THEME_PRESETS).forEach(([themeName, colors]) => {
  if (colors.length !== 8) {
    throw new Error(
      `Theme "${themeName}" must have exactly 8 colors, found ${colors.length}`
    );
  }
});

// ../astro-tractstack/templates/src/utils/compositor/tailwindColors.ts
function getBrandColours(brand) {
  const defaultColors = tailwindColors_default.defaultColors;
  if (brand && typeof brand === "string") {
    const hexColorRegex = /^([A-Fa-f0-9]{6}(?:,[A-Fa-f0-9]{6})*)$/;
    if (hexColorRegex.test(brand)) {
      return brand.split(",");
    } else {
      console.error(
        "Does not match the expected format of hexadecimal colors separated by commas."
      );
    }
  }
  return defaultColors;
}
function getBrandColor(colorVar, brand) {
  const brandColours = getBrandColours(brand);
  const colorName = colorVar.replace("var(--brand-", "").replace(")", "");
  const index = parseInt(colorName) - 1;
  return index >= 0 && index < brandColours.length ? brandColours[index] : null;
}
var COLOR_STYLES = tailwindColors_default.colorStyles;
var customColors = tailwindColors_default.customColors;
var tailwindColors = tailwindColors_default.tailwindColors;
var getTailwindColorOptions = () => {
  const shades = [50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950];
  const standardColors = Object.entries(tailwindColors).flatMap(
    ([colorName, colorShades]) => shades.filter((shade) => {
      const index = shade === 50 ? 0 : shade === 950 ? 10 : shade / 100 - 1;
      return colorShades[index] !== void 0;
    }).map((shade) => `${colorName}-${shade}`)
  );
  const customColorOptions = Object.keys(customColors).map((color) => color);
  return [...standardColors, ...customColorOptions];
};
var tailwindToHex = (tailwindColor, brand) => {
  if (tailwindColor.startsWith(`#`)) return tailwindColor;
  if (tailwindColor.startsWith("bg-brand-")) {
    const brandColor = getBrandColor(`var(--${tailwindColor.slice(3)})`, brand);
    if (brandColor) {
      return brandColor.startsWith("#") ? brandColor : `#${brandColor}`;
    }
  }
  if (tailwindColor.startsWith("brand-")) {
    const brandColor = getBrandColor(`var(--${tailwindColor})`, brand);
    if (brandColor) {
      return brandColor.startsWith("#") ? brandColor : `#${brandColor}`;
    }
  }
  if (tailwindColor.startsWith("bg-")) {
    tailwindColor = tailwindColor.slice(3);
  }
  if (tailwindColor in customColors) {
    return customColors[tailwindColor];
  }
  const [color, shade] = tailwindColor.split("-");
  if (color in tailwindColors) {
    const shadeIndex = shade === "50" ? 0 : shade === "950" ? 10 : parseInt(shade) / 100 - 1;
    return tailwindColors[color][shadeIndex];
  }
  console.log(`getTailwindColor miss`, tailwindColor, brand);
  return tailwindColor.startsWith("#") ? tailwindColor : `#${tailwindColor}`;
};
var colorValues = getTailwindColorOptions();

// ../astro-tractstack/templates/src/utils/compositor/tailwindClasses.ts
var tailwindCoreLayoutClasses = [
  "display",
  "position",
  "flexDIRECTION",
  "flexWRAP",
  "gridAUTOFLOW",
  "gridCOLSPAN",
  "gridROWSPAN"
];
var spacing = [
  "0",
  "1",
  "2",
  "3",
  "4",
  "5",
  "6",
  "7",
  "8",
  "9",
  "10",
  "11",
  "12",
  "14",
  "16",
  "20",
  "24",
  "28",
  "32",
  "36",
  "40",
  "44",
  "48",
  "52",
  "56",
  "60",
  "64",
  "72",
  "80",
  "96",
  "auto",
  "px",
  "0.5",
  "1.5",
  "2.5",
  "3.5",
  "r1",
  "r2",
  "r3",
  "r4",
  "r5",
  "r6",
  "r7",
  "r8",
  "r9",
  "r10",
  "r11",
  "r12",
  "r14",
  "r16",
  "r20"
];
var opacity = [
  "0",
  "5",
  "10",
  "20",
  "25",
  "30",
  "40",
  "50",
  "60",
  "70",
  "75",
  "80",
  "90",
  "95",
  "100"
];
var tailwindClasses = {
  w: {
    values: [
      "0",
      "1",
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "11",
      "12",
      "14",
      "16",
      "20",
      "24",
      "28",
      "32",
      "36",
      "40",
      "44",
      "48",
      "52",
      "56",
      "60",
      "64",
      "72",
      "80",
      "96",
      "auto",
      "px",
      "0.5",
      "1.5",
      "2.5",
      "3.5",
      "1/2",
      "1/3",
      "2/3",
      "1/4",
      "2/4",
      "3/4",
      "1/5",
      "2/5",
      "3/5",
      "4/5",
      "1/6",
      "2/6",
      "3/6",
      "4/6",
      "5/6",
      "1/12",
      "2/12",
      "3/12",
      "4/12",
      "5/12",
      "6/12",
      "7/12",
      "8/12",
      "9/12",
      "10/12",
      "11/12",
      "full",
      "screen",
      "min",
      "max",
      "fit"
    ],
    group: "Layout",
    title: "Width",
    className: "w",
    prefix: "w-",
    priority: 0
  },
  h: {
    values: [
      "0",
      "1",
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "11",
      "12",
      "14",
      "16",
      "20",
      "24",
      "28",
      "32",
      "36",
      "40",
      "44",
      "48",
      "52",
      "56",
      "60",
      "64",
      "72",
      "80",
      "96",
      "auto",
      "px",
      "0.5",
      "1.5",
      "2.5",
      "3.5",
      "1/2",
      "1/3",
      "2/3",
      "1/4",
      "2/4",
      "3/4",
      "1/5",
      "2/5",
      "3/5",
      "4/5",
      "1/6",
      "2/6",
      "3/6",
      "4/6",
      "5/6",
      "full",
      "screen",
      "min",
      "max",
      "fit"
    ],
    group: "Layout",
    title: "Height",
    className: "h",
    prefix: "h-",
    priority: 0
  },
  maxW: {
    values: [
      "0",
      "none",
      "xs",
      "sm",
      "md",
      "lg",
      "xl",
      "2xl",
      "3xl",
      "4xl",
      "5xl",
      "6xl",
      "7xl",
      "full",
      "min",
      "max",
      "fit",
      "prose",
      "screen-sm",
      "screen-md",
      "screen-lg",
      "screen-xl",
      "screen-2xl"
    ],
    group: "Layout",
    title: "Max Width",
    className: "max-w",
    prefix: "max-w-",
    priority: 0
  },
  maxH: {
    values: ["0", "full", "screen", "min", "max", "fit"],
    group: "Layout",
    title: "Max Height",
    className: "max-h",
    prefix: "max-h-",
    priority: 0
  },
  display: {
    values: [
      "block",
      "inline-block",
      "inline",
      "flex",
      "inline-flex",
      "grid",
      "inline-grid",
      "contents",
      "list-item",
      "hidden"
    ],
    group: "Layout",
    title: "Display",
    className: "display",
    prefix: "",
    useKeyAsClass: true,
    priority: 0
  },
  position: {
    values: ["static", "fixed", "absolute", "relative", "sticky"],
    group: "Layout",
    title: "Position",
    className: "position",
    prefix: "",
    useKeyAsClass: true,
    priority: 0
  },
  inset: {
    values: [
      "0",
      "1",
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "11",
      "12",
      "14",
      "16",
      "20",
      "24",
      "28",
      "32",
      "36",
      "40",
      "44",
      "48",
      "52",
      "56",
      "60",
      "64",
      "72",
      "80",
      "96",
      "auto",
      "px",
      "0.5",
      "1.5",
      "2.5",
      "3.5",
      "1/2",
      "1/3",
      "2/3",
      "1/4",
      "2/4",
      "3/4",
      "full"
    ],
    group: "Layout",
    title: "Inset",
    className: "inset",
    prefix: "inset-",
    priority: 0
  },
  z: {
    values: ["0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "auto"],
    group: "Layout",
    title: "Z-Index",
    className: "z",
    prefix: "z-",
    priority: 0
  },
  overflow: {
    values: ["auto", "hidden", "visible", "scroll"],
    group: "Layout",
    title: "Overflow",
    className: "overflow",
    prefix: "overflow-",
    priority: 0
  },
  textCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Typography",
    title: "Text Color",
    className: "text",
    prefix: "text-",
    priority: 0
  },
  textALIGN: {
    values: ["left", "center", "right", "justify", "start", "end"],
    group: "Typography",
    title: "Text Align",
    className: "text",
    prefix: "text-",
    priority: 0
  },
  textSIZE: {
    values: [
      "xs",
      "sm",
      "base",
      "lg",
      "xl",
      "2xl",
      "3xl",
      "4xl",
      "5xl",
      "6xl",
      "7xl",
      "8xl",
      "9xl",
      "rxs",
      "rsm",
      "rbase",
      "rlg",
      "rxl",
      "r2xl",
      "r3xl",
      "r4xl",
      "r5xl",
      "r6xl",
      "r7xl",
      "r8xl",
      "r9xl"
    ],
    group: "Typography",
    title: "Text Size",
    className: "text",
    prefix: "text-",
    priority: 0
  },
  fontFACE: {
    values: ["main", "action", "sans", "serif", "mono"],
    group: "Typography",
    title: "Font Family",
    className: "font",
    prefix: "font-",
    priority: 0
  },
  fontSTYLE: {
    values: ["italic", "not-italic"],
    group: "Typography",
    title: "Font Style",
    className: "font",
    prefix: "",
    useKeyAsClass: true,
    priority: 0
  },
  fontWEIGHT: {
    values: ["normal", "bold"],
    group: "Typography",
    title: "Font Weight",
    className: "font",
    prefix: "font-",
    priority: 0
  },
  textDECORATION: {
    values: ["underline", "overline", "line-through", "no-underline"],
    group: "Typography",
    title: "Text Decoration",
    className: "decoration",
    prefix: "",
    useKeyAsClass: true,
    priority: 0
  },
  textDECORATIONCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Typography",
    title: "Text Decoration Color",
    className: "decoration",
    prefix: "decoration-",
    priority: 0
  },
  textDECORATIONSTYLE: {
    values: ["solid", "double", "dotted", "dashed", "wavy"],
    group: "Typography",
    title: "Text Decoration Style",
    className: "decoration",
    prefix: "decoration-",
    priority: 0
  },
  textDECORATIONTHICKNESS: {
    values: ["auto", "from-font", "0", "1", "2", "4", "8"],
    group: "Typography",
    title: "Text Decoration Thickness",
    className: "decoration",
    prefix: "decoration-",
    priority: 0
  },
  textUNDERLINEOFFSET: {
    values: ["auto", "0", "1", "2", "4", "8"],
    group: "Typography",
    title: "Text Underline Offset",
    className: "underline-offset",
    prefix: "underline-offset-",
    priority: 0
  },
  textTRANSFORM: {
    values: ["uppercase", "lowercase", "capitalize", "normal-case"],
    group: "Typography",
    title: "Text Transform",
    className: "text",
    prefix: "",
    useKeyAsClass: true,
    priority: 0
  },
  textOVERFLOW: {
    values: ["truncate", "text-ellipsis", "text-clip"],
    group: "Typography",
    title: "Text Overflow",
    className: "text",
    prefix: "",
    useKeyAsClass: true,
    priority: 0
  },
  lineHEIGHT: {
    values: [
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "12",
      "14",
      "16",
      "20",
      "none",
      "tight",
      "snug",
      "normal",
      "relaxed",
      "loose"
    ],
    group: "Typography",
    title: "Line Height",
    className: "leading",
    prefix: "leading-",
    priority: 0
  },
  minW: {
    values: ["0", "full", "min", "max", "fit", "[50%]"],
    group: "Layout",
    title: "Min Width",
    className: "min-w",
    prefix: "min-w-",
    priority: 0
  },
  minH: {
    values: ["0", "full", "screen", "min", "max", "fit"],
    group: "Layout",
    title: "Min Height",
    className: "min-h",
    prefix: "min-h-",
    priority: 0
  },
  letterSPACING: {
    values: ["tighter", "tight", "normal", "wide", "wider", "widest"],
    group: "Typography",
    title: "Letter Spacing",
    className: "tracking",
    prefix: "tracking-",
    priority: 0
  },
  objectFIT: {
    values: ["contain", "cover", "fill", "none", "scale-down"],
    group: "Layout",
    title: "Object Fit",
    className: "object",
    prefix: "object-",
    priority: 0
  },
  objectPOSITION: {
    values: [
      "bottom",
      "center",
      "left",
      "left-bottom",
      "left-top",
      "right",
      "right-bottom",
      "right-top",
      "top"
    ],
    group: "Layout",
    title: "Object Position",
    className: "object",
    prefix: "object-",
    priority: 0
  },
  aspectRATIO: {
    values: ["auto", "square", "video"],
    group: "Layout",
    title: "Aspect Ratio",
    className: "aspect",
    prefix: "aspect-",
    priority: 0
  },
  textWRAP: {
    values: ["wrap", "nowrap", "balance", "pretty"],
    group: "Typography",
    title: "Text Wrap",
    className: "text",
    prefix: "text-",
    priority: 0
  },
  accentCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Colors",
    title: "Accent Color",
    className: "accent",
    prefix: "accent-",
    priority: 2
  },
  breakUTILITIES: {
    values: ["normal", "words", "all", "keep"],
    group: "Typography",
    title: "Break",
    className: "break",
    prefix: "break-",
    priority: 0
  },
  gridCOLSPAN: {
    values: [
      "auto",
      "span-1",
      "span-2",
      "span-3",
      "span-4",
      "span-5",
      "span-6",
      "span-7",
      "span-8",
      "span-9",
      "span-10",
      "span-11",
      "span-12",
      "span-full"
    ],
    group: "Flexbox & Grid",
    title: "Grid Column Span",
    className: "col",
    prefix: "col-",
    priority: 1
  },
  gridROWSPAN: {
    values: [
      "auto",
      "span-1",
      "span-2",
      "span-3",
      "span-4",
      "span-5",
      "span-6",
      "span-full"
    ],
    group: "Flexbox & Grid",
    title: "Grid Row Span",
    className: "row",
    prefix: "row-",
    priority: 1
  },
  gridAUTOFLOW: {
    values: ["row", "col", "dense", "row-dense", "col-dense"],
    group: "Flexbox & Grid",
    title: "Grid Auto Flow",
    className: "grid-flow",
    prefix: "grid-flow-",
    priority: 1
  },
  placeITEMS: {
    values: ["start", "end", "center", "baseline", "stretch"],
    group: "Flexbox & Grid",
    title: "Place Items",
    className: "place-items",
    prefix: "place-items-",
    priority: 1
  },
  placeCONTENT: {
    values: [
      "start",
      "end",
      "center",
      "between",
      "around",
      "evenly",
      "stretch"
    ],
    group: "Flexbox & Grid",
    title: "Place Content",
    className: "place-content",
    prefix: "place-content-",
    priority: 1
  },
  placeSELF: {
    values: ["auto", "start", "end", "center", "stretch"],
    group: "Flexbox & Grid",
    title: "Place Self",
    className: "place-self",
    prefix: "place-self-",
    priority: 1
  },
  orderORDER: {
    values: [
      "first",
      "last",
      "none",
      "1",
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "11",
      "12"
    ],
    group: "Flexbox & Grid",
    title: "Order",
    className: "order",
    prefix: "order-",
    priority: 1
  },
  m: {
    values: [...spacing],
    group: "Spacing",
    title: "Margin",
    className: "m",
    prefix: "m-",
    priority: 1,
    allowNegative: true
  },
  mx: {
    values: [...spacing],
    group: "Spacing",
    title: "Margin X",
    className: "mx",
    prefix: "mx-",
    priority: 1,
    allowNegative: true
  },
  my: {
    values: [...spacing],
    group: "Spacing",
    title: "Margin Y",
    className: "my",
    prefix: "my-",
    priority: 1,
    allowNegative: true
  },
  mt: {
    values: [...spacing],
    group: "Spacing",
    title: "Margin Top",
    className: "mt",
    prefix: "mt-",
    priority: 1,
    allowNegative: true
  },
  mr: {
    values: [...spacing],
    group: "Spacing",
    title: "Margin Right",
    className: "mr",
    prefix: "mr-",
    priority: 1,
    allowNegative: true
  },
  mb: {
    values: [...spacing],
    group: "Spacing",
    title: "Margin Bottom",
    className: "mb",
    prefix: "mb-",
    priority: 1,
    allowNegative: true
  },
  ml: {
    values: [...spacing],
    group: "Spacing",
    title: "Margin Left",
    className: "ml",
    prefix: "ml-",
    priority: 1,
    allowNegative: true
  },
  p: {
    values: [...spacing],
    group: "Spacing",
    title: "Padding",
    className: "p",
    prefix: "p-",
    priority: 1
  },
  px: {
    values: [...spacing],
    group: "Spacing",
    title: "Padding X",
    className: "px",
    prefix: "px-",
    priority: 1
  },
  py: {
    values: [...spacing],
    group: "Spacing",
    title: "Padding Y",
    className: "py",
    prefix: "py-",
    priority: 1
  },
  pt: {
    values: [...spacing],
    group: "Spacing",
    title: "Padding Top",
    className: "pt",
    prefix: "pt-",
    priority: 1
  },
  pr: {
    values: [...spacing],
    group: "Spacing",
    title: "Padding Right",
    className: "pr",
    prefix: "pr-",
    priority: 1
  },
  pb: {
    values: [...spacing],
    group: "Spacing",
    title: "Padding Bottom",
    className: "pb",
    prefix: "pb-",
    priority: 1
  },
  pl: {
    values: [...spacing],
    group: "Spacing",
    title: "Padding Left",
    className: "pl",
    prefix: "pl-",
    priority: 1
  },
  spaceX: {
    values: [...spacing],
    group: "Spacing",
    title: "Space Between X",
    className: "space-x",
    prefix: "space-x-",
    priority: 1,
    allowNegative: true
  },
  spaceY: {
    values: [...spacing],
    group: "Spacing",
    title: "Space Between Y",
    className: "space-y",
    prefix: "space-y-",
    priority: 1,
    allowNegative: true
  },
  flex: {
    values: ["1", "auto", "initial", "none"],
    group: "Flexbox",
    title: "Flex",
    className: "flex",
    prefix: "flex-",
    priority: 1
  },
  flexDIRECTION: {
    values: ["row", "row-reverse", "col", "col-reverse"],
    group: "Flexbox",
    title: "Flex Direction",
    className: "flex",
    prefix: "flex-",
    priority: 1
  },
  flexWRAP: {
    values: ["wrap", "wrap-reverse", "nowrap"],
    group: "Flexbox",
    title: "Flex Wrap",
    className: "flex",
    prefix: "flex-",
    priority: 1
  },
  flexGROW: {
    values: ["0", "1"],
    group: "Flexbox",
    title: "Flex Grow",
    className: "grow",
    prefix: "grow-",
    priority: 1
  },
  flexSHRINK: {
    values: ["0", "1"],
    group: "Flexbox",
    title: "Flex Shrink",
    className: "shrink",
    prefix: "shrink-",
    priority: 1
  },
  flexBASIS: {
    values: [
      ...spacing,
      "1/2",
      "1/3",
      "2/3",
      "1/4",
      "3/4",
      "1/5",
      "2/5",
      "3/5",
      "4/5",
      "1/6",
      "5/6",
      "1/12",
      "5/12",
      "7/12",
      "11/12",
      "full"
    ],
    group: "Flexbox",
    title: "Flex Basis",
    className: "basis",
    prefix: "basis-",
    priority: 1
  },
  justifyITEMS: {
    values: ["start", "end", "center", "stretch"],
    group: "Flexbox",
    title: "Justify Items",
    className: "justify-items",
    prefix: "justify-items-",
    priority: 1
  },
  justifyCONTENT: {
    values: ["start", "end", "center", "between", "around", "evenly"],
    group: "Flexbox",
    title: "Justify Content",
    className: "justify",
    prefix: "justify-",
    priority: 1
  },
  alignITEMS: {
    values: ["start", "end", "center", "baseline", "stretch"],
    group: "Flexbox",
    title: "Align Items",
    className: "items",
    prefix: "items-",
    priority: 1
  },
  gap: {
    values: [
      "0",
      "1",
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "11",
      "12",
      "14",
      "16",
      "20",
      "24",
      "28",
      "32",
      "36",
      "40",
      "44",
      "48",
      "52",
      "56",
      "60",
      "64",
      "72",
      "80",
      "96",
      "px",
      "0.5",
      "1.5",
      "2.5",
      "3.5"
    ],
    group: "Flexbox",
    title: "Gap",
    className: "gap",
    prefix: "gap-",
    priority: 1
  },
  gapX: {
    values: [
      "0",
      "1",
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "11",
      "12",
      "14",
      "16",
      "20",
      "24",
      "28",
      "32",
      "36",
      "40",
      "44",
      "48",
      "52",
      "56",
      "60",
      "64",
      "72",
      "80",
      "96",
      "px",
      "0.5",
      "1.5",
      "2.5",
      "3.5"
    ],
    group: "Flexbox",
    title: "Gap X",
    className: "gap-x",
    prefix: "gap-x-",
    priority: 1
  },
  gapY: {
    values: [
      "0",
      "1",
      "2",
      "3",
      "4",
      "5",
      "6",
      "7",
      "8",
      "9",
      "10",
      "11",
      "12",
      "14",
      "16",
      "20",
      "24",
      "28",
      "32",
      "36",
      "40",
      "44",
      "48",
      "52",
      "56",
      "60",
      "64",
      "72",
      "80",
      "96",
      "px",
      "0.5",
      "1.5",
      "2.5",
      "3.5"
    ],
    group: "Flexbox",
    title: "Gap Y",
    className: "gap-y",
    prefix: "gap-y-",
    priority: 1
  },
  borderSTYLE: {
    values: ["solid", "dashed", "dotted", "double", "hidden", "none"],
    group: "Borders",
    title: "Border Style",
    className: "border",
    prefix: "border-",
    priority: 2
  },
  borderWIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Border Width",
    className: "border",
    prefix: "border-",
    priority: 2
  },
  borderT_WIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Border Top Width",
    className: "border-t",
    prefix: "border-t-",
    priority: 2
  },
  borderR_WIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Border Right Width",
    className: "border-r",
    prefix: "border-r-",
    priority: 2
  },
  borderB_WIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Border Bottom Width",
    className: "border-b",
    prefix: "border-b-",
    priority: 2
  },
  borderL_WIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Border Left Width",
    className: "border-l",
    prefix: "border-l-",
    priority: 2
  },
  borderCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Borders",
    title: "Border Color",
    className: "border",
    prefix: "border-",
    priority: 2
  },
  rounded: {
    values: ["none", "sm", "md", "lg", "xl", "2xl", "3xl", "full"],
    group: "Borders",
    title: "Border Radius",
    className: "rounded",
    prefix: "rounded-",
    priority: 2
  },
  divideWIDTH: {
    values: ["0", "2", "4", "8"],
    group: "Borders",
    title: "Divide Width",
    className: "divide-x",
    prefix: "divide-x-",
    priority: 2
  },
  divideCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Borders",
    title: "Divide Color",
    className: "divide",
    prefix: "divide-",
    priority: 2
  },
  divideSTYLE: {
    values: ["solid", "dashed", "dotted", "double", "none"],
    group: "Borders",
    title: "Divide Style",
    className: "divide",
    prefix: "divide-",
    priority: 2
  },
  outlineWIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Outline Width",
    className: "outline",
    prefix: "outline-",
    priority: 2
  },
  outlineCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Borders",
    title: "Outline Color",
    className: "outline",
    prefix: "outline-",
    priority: 2
  },
  outlineSTYLE: {
    values: ["none", "solid", "dashed", "dotted", "double"],
    group: "Borders",
    title: "Outline Style",
    className: "outline",
    prefix: "outline-",
    priority: 2
  },
  ringWIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Ring Width",
    className: "ring",
    prefix: "ring-",
    priority: 2
  },
  ringCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Borders",
    title: "Ring Color",
    className: "ring",
    prefix: "ring-",
    priority: 2
  },
  ringOffsetWIDTH: {
    values: ["0", "1", "2", "4", "8"],
    group: "Borders",
    title: "Ring Offset Width",
    className: "ring-offset",
    prefix: "ring-offset-",
    priority: 2
  },
  ringOffsetCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Borders",
    title: "Ring Offset Color",
    className: "ring-offset",
    prefix: "ring-offset-",
    priority: 2
  },
  bgCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Backgrounds",
    title: "Background Color",
    className: "bg",
    prefix: "bg-",
    priority: 2
  },
  bgOPACITY: {
    values: [...opacity],
    group: "Backgrounds",
    title: "Background Opacity",
    className: "bg-opacity",
    prefix: "bg-opacity-",
    priority: 2
  },
  bgPOSITION: {
    values: [
      "bottom",
      "center",
      "left",
      "left-bottom",
      "left-top",
      "right",
      "right-bottom",
      "right-top",
      "top"
    ],
    group: "Backgrounds",
    title: "Background Position",
    className: "bg",
    prefix: "bg-",
    priority: 2
  },
  bgSIZE: {
    values: ["auto", "cover", "contain"],
    group: "Backgrounds",
    title: "Background Size",
    className: "bg",
    prefix: "bg-",
    priority: 2
  },
  bgREPEAT: {
    values: ["repeat", "no-repeat", "repeat-x", "repeat-y", "round", "space"],
    group: "Backgrounds",
    title: "Background Repeat",
    className: "bg",
    prefix: "bg-",
    priority: 2
  },
  bgATTACHMENT: {
    values: ["fixed", "local", "scroll"],
    group: "Backgrounds",
    title: "Background Attachment",
    className: "bg",
    prefix: "bg-",
    priority: 2
  },
  bgCLIP: {
    values: ["border", "padding", "content", "text"],
    group: "Backgrounds",
    title: "Background Clip",
    className: "bg-clip",
    prefix: "bg-clip-",
    priority: 2
  },
  bgORIGIN: {
    values: ["border", "padding", "content"],
    group: "Backgrounds",
    title: "Background Origin",
    className: "bg-origin",
    prefix: "bg-origin-",
    priority: 2
  },
  bgGradientDIRECTION: {
    values: ["t", "tr", "r", "br", "b", "bl", "l", "tl"],
    group: "Backgrounds",
    title: "Gradient Direction",
    className: "bg-gradient-to",
    prefix: "bg-gradient-to-",
    priority: 2
  },
  gradientFrom: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Backgrounds",
    title: "Gradient From",
    className: "from",
    prefix: "from-",
    priority: 2
  },
  gradientVia: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Backgrounds",
    title: "Gradient Via",
    className: "via",
    prefix: "via-",
    priority: 2
  },
  gradientTo: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Backgrounds",
    title: "Gradient To",
    className: "to",
    prefix: "to-",
    priority: 2
  },
  fill: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Colors",
    title: "Fill Color",
    className: "fill",
    prefix: "fill-",
    priority: 2
  },
  strokeCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Colors",
    title: "Stroke Color",
    className: "stroke",
    prefix: "stroke-",
    priority: 2
  },
  strokeSIZE: {
    values: ["0", "1", "2"],
    group: "Colors",
    title: "Stroke Size",
    className: "stroke",
    prefix: "stroke-",
    priority: 2
  },
  textOPACITY: {
    values: [...opacity],
    group: "Colors",
    title: "Text Opacity",
    className: "text-opacity",
    prefix: "text-opacity-",
    priority: 2
  },
  placeholderCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Colors",
    title: "Placeholder Color",
    className: "placeholder",
    prefix: "placeholder-",
    priority: 2
  },
  placeholderOPACITY: {
    values: [...opacity],
    group: "Colors",
    title: "Placeholder Opacity",
    className: "placeholder-opacity",
    prefix: "placeholder-opacity-",
    priority: 2
  },
  isolate: {
    values: ["isolate", "isolation-auto"],
    group: "Effects",
    title: "Isolation",
    className: "isolation",
    prefix: "",
    useKeyAsClass: true,
    priority: 3
  },
  transition: {
    values: ["none", "all", "colors", "opacity", "shadow", "transform"],
    group: "Transitions",
    title: "Transition Property",
    className: "transition",
    prefix: "transition-",
    priority: 3
  },
  scale: {
    values: ["0", "50", "75", "90", "95", "100", "105", "110", "125", "150"],
    group: "Transforms",
    title: "Scale",
    className: "scale",
    prefix: "scale-",
    priority: 3
  },
  skew: {
    values: ["0", "1", "2", "3", "6", "12"],
    group: "Transforms",
    title: "Skew",
    className: "skew-x",
    prefix: "skew-x-",
    priority: 3,
    allowNegative: true
  },
  translate: {
    values: [
      ...spacing.slice(0, 31),
      "1/2",
      "1/3",
      "1/4",
      "2/3",
      "3/4",
      "full"
    ],
    group: "Transforms",
    title: "Translate",
    className: "translate-x",
    prefix: "translate-x-",
    priority: 3,
    allowNegative: true
  },
  transformORIGIN: {
    values: [
      "center",
      "top",
      "top-right",
      "right",
      "bottom-right",
      "bottom",
      "bottom-left",
      "left",
      "top-left"
    ],
    group: "Transforms",
    title: "Transform Origin",
    className: "origin",
    prefix: "origin-",
    priority: 3
  },
  listSTYLETYPE: {
    values: ["none", "disc", "decimal"],
    group: "Typography",
    title: "List Style Type",
    className: "list",
    prefix: "list-",
    priority: 0
  },
  listSTYLEPOSITION: {
    values: ["inside", "outside"],
    group: "Typography",
    title: "List Style Position",
    className: "list",
    prefix: "list-",
    priority: 0
  },
  rotate: {
    values: ["0", "1", "2", "3", "6", "12", "45", "90", "180"],
    group: "Effects",
    title: "Rotate",
    className: "rotate",
    prefix: "rotate-",
    priority: 3,
    allowNegative: true
  },
  opacity: {
    values: [...opacity],
    group: "Effects",
    title: "Opacity",
    className: "opacity",
    prefix: "opacity-",
    priority: 3
  },
  mixBlendMODE: {
    values: [
      "normal",
      "multiply",
      "screen",
      "overlay",
      "darken",
      "lighten",
      "color-dodge",
      "color-burn",
      "hard-light",
      "soft-light",
      "difference",
      "exclusion",
      "hue",
      "saturation",
      "color",
      "luminosity"
    ],
    group: "Effects",
    title: "Mix Blend Mode",
    className: "mix-blend",
    prefix: "mix-blend-",
    priority: 3
  },
  backgroundBlendMODE: {
    values: [
      "normal",
      "multiply",
      "screen",
      "overlay",
      "darken",
      "lighten",
      "color-dodge",
      "color-burn",
      "hard-light",
      "soft-light",
      "difference",
      "exclusion",
      "hue",
      "saturation",
      "color",
      "luminosity"
    ],
    group: "Effects",
    title: "Background Blend Mode",
    className: "bg-blend",
    prefix: "bg-blend-",
    priority: 3
  },
  shadow: {
    values: ["sm", "md", "lg", "xl", "2xl", "inner", "none"],
    group: "Effects",
    title: "Box Shadow",
    className: "shadow",
    prefix: "shadow-",
    priority: 3
  },
  boxShadowCOLOR: {
    values: ["inherit", "current", "transparent", ...colorValues],
    group: "Effects",
    title: "Box Shadow Color",
    className: "shadow",
    prefix: "shadow-",
    priority: 3
  },
  filter: {
    values: ["none"],
    group: "Effects",
    title: "Filter",
    className: "filter",
    prefix: "filter-",
    useKeyAsClass: true,
    priority: 3
  },
  blur: {
    values: ["none", "sm", "md", "lg", "xl", "2xl", "3xl"],
    group: "Effects",
    title: "Blur",
    className: "blur",
    prefix: "blur-",
    priority: 3
  },
  brightness: {
    values: [
      "0",
      "50",
      "75",
      "90",
      "95",
      "100",
      "105",
      "110",
      "125",
      "150",
      "200"
    ],
    group: "Effects",
    title: "Brightness",
    className: "brightness",
    prefix: "brightness-",
    priority: 3
  },
  contrast: {
    values: ["0", "50", "75", "100", "125", "150", "200"],
    group: "Effects",
    title: "Contrast",
    className: "contrast",
    prefix: "contrast-",
    priority: 3
  },
  dropSHADOW: {
    values: ["sm", "md", "lg", "xl", "2xl", "none"],
    group: "Effects",
    title: "Drop Shadow",
    className: "drop-shadow",
    prefix: "drop-shadow-",
    priority: 3
  },
  grayscale: {
    values: ["0", "1"],
    group: "Effects",
    title: "Grayscale",
    className: "grayscale",
    prefix: "grayscale-",
    priority: 3
  },
  hueROTATE: {
    values: ["0", "15", "30", "60", "90", "180"],
    group: "Effects",
    title: "Hue Rotate",
    className: "hue-rotate",
    prefix: "hue-rotate-",
    priority: 3,
    allowNegative: true
  },
  invert: {
    values: ["0", "1"],
    group: "Effects",
    title: "Invert",
    className: "invert",
    prefix: "invert-",
    priority: 3
  },
  saturate: {
    values: ["0", "50", "100", "150", "200"],
    group: "Effects",
    title: "Saturate",
    className: "saturate",
    prefix: "saturate-",
    priority: 3
  },
  sepia: {
    values: ["0", "1"],
    group: "Effects",
    title: "Sepia",
    className: "sepia",
    prefix: "sepia-",
    priority: 3
  },
  backdropFILTER: {
    values: ["none"],
    group: "Effects",
    title: "Backdrop Filter",
    className: "backdrop",
    prefix: "backdrop-",
    useKeyAsClass: true,
    priority: 3
  },
  backdropBLUR: {
    values: ["none", "sm", "md", "lg", "xl", "2xl", "3xl"],
    group: "Effects",
    title: "Backdrop Blur",
    className: "backdrop-blur",
    prefix: "backdrop-blur-",
    priority: 3
  },
  backdropBRIGHTNESS: {
    values: [
      "0",
      "50",
      "75",
      "90",
      "95",
      "100",
      "105",
      "110",
      "125",
      "150",
      "200"
    ],
    group: "Effects",
    title: "Backdrop Brightness",
    className: "backdrop-brightness",
    prefix: "backdrop-brightness-",
    priority: 3
  },
  backdropCONTRAST: {
    values: ["0", "50", "75", "100", "125", "150", "200"],
    group: "Effects",
    title: "Backdrop Contrast",
    className: "backdrop-contrast",
    prefix: "backdrop-contrast-",
    priority: 3
  },
  backdropGRAYSCALE: {
    values: ["0", "1"],
    group: "Effects",
    title: "Backdrop Grayscale",
    className: "backdrop-grayscale",
    prefix: "backdrop-grayscale-",
    priority: 3
  },
  backdropHueROTATE: {
    values: ["0", "15", "30", "60", "90", "180"],
    group: "Effects",
    title: "Backdrop Hue Rotate",
    className: "backdrop-hue-rotate",
    prefix: "backdrop-hue-rotate-",
    priority: 3,
    allowNegative: true
  },
  backdropINVERT: {
    values: ["0", "1"],
    group: "Effects",
    title: "Backdrop Invert",
    className: "backdrop-invert",
    prefix: "backdrop-invert-",
    priority: 3
  },
  backdropOPACITY: {
    values: [
      "0",
      "5",
      "10",
      "20",
      "25",
      "30",
      "40",
      "50",
      "60",
      "70",
      "75",
      "80",
      "90",
      "95",
      "100"
    ],
    group: "Effects",
    title: "Backdrop Opacity",
    className: "backdrop-opacity",
    prefix: "backdrop-opacity-",
    priority: 3
  },
  backdropSATURATE: {
    values: ["0", "50", "100", "150", "200"],
    group: "Effects",
    title: "Backdrop Saturate",
    className: "backdrop-saturate",
    prefix: "backdrop-saturate-",
    priority: 3
  },
  backdropSEPIA: {
    values: ["0", "1"],
    group: "Effects",
    title: "Backdrop Sepia",
    className: "backdrop-sepia",
    prefix: "backdrop-sepia-",
    priority: 3
  },
  transitionDURATION: {
    values: ["75", "100", "150", "200", "300", "500", "700", "1000"],
    group: "Transitions",
    title: "Transition Duration",
    className: "duration",
    prefix: "duration-",
    priority: 3
  },
  transitionTimingFUNCTION: {
    values: ["linear", "in", "out", "in-out"],
    group: "Transitions",
    title: "Transition Timing Function",
    className: "ease",
    prefix: "ease-",
    priority: 3
  },
  transitionDELAY: {
    values: ["75", "100", "150", "200", "300", "500", "700", "1000"],
    group: "Transitions",
    title: "Transition Delay",
    className: "delay",
    prefix: "delay-",
    priority: 3
  },
  animate: {
    values: ["none", "spin", "ping", "pulse", "bounce"],
    group: "Transitions",
    title: "Animation",
    className: "animate",
    prefix: "animate-",
    priority: 3
  },
  cursor: {
    values: [
      "auto",
      "default",
      "pointer",
      "wait",
      "text",
      "move",
      "help",
      "not-allowed",
      "none",
      "context-menu",
      "progress",
      "cell",
      "crosshair",
      "vertical-text",
      "alias",
      "copy",
      "no-drop",
      "grab",
      "grabbing",
      "all-scroll",
      "col-resize",
      "row-resize",
      "n-resize",
      "e-resize",
      "s-resize",
      "w-resize",
      "ne-resize",
      "nw-resize",
      "se-resize",
      "sw-resize",
      "ew-resize",
      "ns-resize",
      "nesw-resize",
      "nwse-resize",
      "zoom-in",
      "zoom-out"
    ],
    group: "Interactivity",
    title: "Cursor",
    className: "cursor",
    prefix: "cursor-",
    priority: 3
  },
  appearance: {
    values: ["none", "auto"],
    group: "Interactivity",
    title: "Appearance",
    className: "appearance",
    prefix: "appearance-",
    priority: 3
  },
  pointerEVENTS: {
    values: ["none", "auto"],
    group: "Interactivity",
    title: "Pointer Events",
    className: "pointer-events",
    prefix: "pointer-events-",
    priority: 3
  },
  resize: {
    values: ["none", "y", "x", ""],
    group: "Interactivity",
    title: "Resize",
    className: "resize",
    prefix: "resize-",
    priority: 3
  },
  scrollBEHAVIOR: {
    values: ["auto", "smooth"],
    group: "Interactivity",
    title: "Scroll Behavior",
    className: "scroll",
    prefix: "scroll-",
    priority: 3
  },
  scrollMARGIN: {
    values: [...spacing],
    group: "Interactivity",
    title: "Scroll Margin",
    className: "scroll-m",
    prefix: "scroll-m-",
    priority: 3,
    allowNegative: true
  },
  scrollSNAP: {
    values: ["none", "x", "y", "both"],
    group: "Interactivity",
    title: "Scroll Snap",
    className: "snap",
    prefix: "snap-",
    priority: 3
  },
  touchACTION: {
    values: [
      "auto",
      "none",
      "pan-x",
      "pan-left",
      "pan-right",
      "pan-y",
      "pan-up",
      "pan-down",
      "pinch-zoom",
      "manipulation"
    ],
    group: "Interactivity",
    title: "Touch Action",
    className: "touch",
    prefix: "touch-",
    priority: 3
  },
  userSELECT: {
    values: ["none", "text", "all", "auto"],
    group: "Interactivity",
    title: "User Select",
    className: "select",
    prefix: "select-",
    priority: 3
  },
  willCHANGE: {
    values: ["auto", "scroll", "contents", "transform"],
    group: "Interactivity",
    title: "Will Change",
    className: "will-change",
    prefix: "will-change-",
    priority: 3
  },
  screenREADERS: {
    values: ["sr-only", "not-sr-only"],
    group: "Accessibility",
    title: "Screen Readers",
    className: "sr-only",
    prefix: "",
    useKeyAsClass: true,
    priority: 3
  }
};

// ../astro-tractstack/templates/src/utils/compositor/reduceNodesClassNames.ts
var tailwindModifier = ["", "md:", "xl:"];
var tailwindCoreModifier = ["", "md:", "xl:"];
var stripViewportPrefixes = (classes) => {
  return classes.map(
    (classStr) => classStr.split(" ").map((cls) => cls.replace(/^(xs:|md:|xl:)/, "")).join(" ")
  );
};
var mergeWithCascade = (baseStyles, overrideStyles, viewport) => {
  if (viewport === "auto") {
    return {};
  }
  const viewportOrder = ["mobile", "tablet", "desktop"];
  const viewportIndex = viewportOrder.indexOf(viewport);
  let result = {};
  for (let i = 0; i <= viewportIndex; i++) {
    const currentViewport = viewportOrder[i];
    if (baseStyles[currentViewport]) {
      result = { ...result, ...baseStyles[currentViewport] };
    }
  }
  for (let i = 0; i <= viewportIndex; i++) {
    const currentViewport = viewportOrder[i];
    if (overrideStyles[currentViewport]) {
      result = { ...result, ...overrideStyles[currentViewport] };
    }
  }
  return result;
};
var reduceClassName = (selector, v, viewportIndex) => {
  if (!selector) return "";
  const modifier = viewportIndex === -1 ? tailwindCoreLayoutClasses.includes(selector) ? tailwindCoreModifier[0] : "" : tailwindModifier[viewportIndex];
  const { className, prefix, useKeyAsClass } = getTailwindClassInfo(selector);
  const thisSelector = useKeyAsClass ? selector : className;
  const applyPrefix = (value) => {
    return value.startsWith(prefix) ? value : `${prefix}${value}`;
  };
  if (typeof v === "boolean")
    console.log(
      `DEPRECATED STYLE FOUND in classNamesPayload`,
      selector,
      v,
      viewportIndex
    );
  if (v === false || v === null || v === void 0) return "";
  if (typeof v === "boolean")
    return `${modifier}${applyPrefix(v ? thisSelector : "")}`;
  if (v === "true") return `${modifier}${applyPrefix(thisSelector)}`;
  if (typeof v === "string" && v[0] === "!")
    return `${modifier}-${applyPrefix(`${thisSelector}-${v.substring(1)}`)}`;
  if ((typeof v === "string" || typeof v === "number") && selector === "animate")
    return `motion-safe:${modifier}${applyPrefix(`${thisSelector}-${v}`)}`;
  if (useKeyAsClass && typeof v === "string")
    return `${modifier}${applyPrefix(v)}`;
  if (typeof v === "string" || typeof v === "number") {
    if (typeof v === "string" && v.trim() === "") {
      return "";
    }
    if (typeof v === "string" && v.startsWith("-")) {
      return `${modifier}-${applyPrefix(`${thisSelector}${v}`)}`;
    }
    return `${modifier}${applyPrefix(`${thisSelector}-${v}`)}`;
  }
  return "";
};
var processClassesForViewports = (classes, override, count = 1) => {
  const processForViewport = (viewport) => {
    const results = [];
    for (let i = 0; i < count; i++) {
      const cascadedStyles = mergeWithCascade(
        classes,
        override,
        viewport
      );
      const classesForViewport = [];
      for (const [selector, value] of Object.entries(cascadedStyles)) {
        classesForViewport.push(reduceClassName(selector, value, -1));
      }
      results.push(
        classesForViewport.length > 0 ? classesForViewport.join(" ") : " "
      );
    }
    return results;
  };
  const mobile = processForViewport("mobile");
  const tablet = processForViewport("tablet");
  const desktop = processForViewport("desktop");
  const all = mobile.map((_, index) => {
    const mobileClasses = mobile[index].split(" ");
    const tabletClasses = tablet[index].split(" ");
    const desktopClasses = desktop[index].split(" ");
    const combinedClasses = new Set(mobileClasses);
    tabletClasses.forEach((cls) => {
      const baseClass = cls.replace(/(xs:|md:|xl:)/g, "");
      if (cls.length > 0 && !mobileClasses.includes(baseClass)) {
        combinedClasses.add(`md:${baseClass}`);
      }
    });
    desktopClasses.forEach((cls) => {
      const baseClass = cls.replace(/(xs:|md:|xl:)/g, "");
      if (cls.length > 0 && !mobileClasses.includes(baseClass) && !tabletClasses.includes(baseClass)) {
        combinedClasses.add(`xl:${baseClass}`);
      }
    });
    return Array.from(combinedClasses).join(" ");
  });
  return [
    all,
    stripViewportPrefixes(mobile),
    stripViewportPrefixes(tablet),
    stripViewportPrefixes(desktop)
  ];
};
function getTailwindClassInfo(selector) {
  const classInfo = tailwindClasses[selector];
  if (!classInfo) {
    return { className: selector, prefix: "", values: [] };
  }
  return {
    className: classInfo.className,
    prefix: classInfo.prefix,
    values: classInfo.values,
    useKeyAsClass: classInfo.useKeyAsClass
  };
}

// ../astro-tractstack/templates/src/stores/notificationSystem.ts
init_define_import_meta_env();
var NotificationSystem = class {
  subscriptions = /* @__PURE__ */ new Map();
  /**
   * Subscribe to a specific key
   * @param key - The key to listen for updates
   * @param callback - The callback to invoke on updates
   * @returns Unsubscribe function
   */
  subscribe(key, callback) {
    if (!this.subscriptions.has(key)) {
      this.subscriptions.set(key, /* @__PURE__ */ new Set());
    }
    this.subscriptions.get(key).add(callback);
    return () => {
      this.subscriptions.get(key)?.delete(callback);
      if (this.subscriptions.get(key)?.size === 0) {
        this.subscriptions.delete(key);
      }
    };
  }
  clear() {
    this.subscriptions.clear();
  }
  /**
   * Notify subscribers for a specific key with a payload
   * @param key - The key to notify about
   * @param payload - The payload to send to subscribers
   */
  notify(key, payload) {
    const subscribers = this.subscriptions.get(key);
    if (subscribers) {
      subscribers.forEach((callback) => callback(payload));
    }
  }
};

// ../astro-tractstack/templates/src/utils/helpers.ts
init_define_import_meta_env();
var import_react = __toESM(require_react(), 1);

// ../astro-tractstack/templates/src/constants/stopWords.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/helpers.ts
var progressInterval = null;
var safetyTimeout = null;
function startLoadingAnimation() {
  const loadingIndicator = document.getElementById(
    "loading-indicator"
  );
  if (window.matchMedia("(prefers-reduced-motion: no-preference)").matches && loadingIndicator) {
    if (safetyTimeout !== null) {
      clearTimeout(safetyTimeout);
      safetyTimeout = null;
    }
    loadingIndicator.style.transform = "scaleX(0)";
    loadingIndicator.style.display = "block";
    let progress = 0;
    progressInterval = setInterval(() => {
      progress += 2;
      if (progress > 90) {
        if (progressInterval !== null) {
          clearInterval(progressInterval);
        }
        return;
      }
      loadingIndicator.style.transform = `scaleX(${progress / 100})`;
    }, 20);
    safetyTimeout = setTimeout(() => {
      stopLoadingAnimation();
    }, 1e4);
  }
}
function stopLoadingAnimation() {
  const loadingIndicator = document.getElementById(
    "loading-indicator"
  );
  const content = document.getElementById("content");
  if (safetyTimeout !== null) {
    clearTimeout(safetyTimeout);
    safetyTimeout = null;
  }
  if (window.matchMedia("(prefers-reduced-motion: no-preference)").matches && loadingIndicator) {
    if (progressInterval !== null) {
      clearInterval(progressInterval);
      progressInterval = null;
    }
    loadingIndicator.style.transform = "scaleX(1)";
    content.style.opacity = "1";
    setTimeout(() => {
      loadingIndicator.style.display = "none";
      loadingIndicator.style.transform = "scaleX(0)";
    }, 300);
  }
}
function emergencyStopAllLoading() {
  console.warn("EMERGENCY: Force stopping all loading animations");
  if (progressInterval !== null) {
    clearInterval(progressInterval);
    progressInterval = null;
  }
  if (safetyTimeout !== null) {
    clearTimeout(safetyTimeout);
    safetyTimeout = null;
  }
  const loadingIndicator = document.getElementById("loading-indicator");
  if (loadingIndicator) {
    loadingIndicator.style.display = "none";
    loadingIndicator.style.transform = "scaleX(0)";
  }
  const content = document.getElementById("content");
  if (content) {
    content.style.opacity = "1";
  }
  document.querySelectorAll('[class*="animate-spin"]').forEach((el) => {
    el.style.display = "none";
  });
}
if (typeof window !== "undefined") {
  window.emergencyStopAllLoading = emergencyStopAllLoading;
}
function cloneDeep(obj) {
  return JSON.parse(JSON.stringify(obj));
}
function isDeepEqual(obj1, obj2, excludeKeys = []) {
  if (typeof obj1 !== "object" || typeof obj2 !== "object" || obj1 === null || obj2 === null) {
    return obj1 === obj2;
  }
  const keys1 = Object.keys(obj1).filter((key) => !excludeKeys.includes(key));
  const keys2 = Object.keys(obj2).filter((key) => !excludeKeys.includes(key));
  if (keys1.length !== keys2.length) {
    return false;
  }
  for (const key of keys1) {
    if (!keys2.includes(key) || !isDeepEqual(obj1[key], obj2[key], excludeKeys)) {
      return false;
    }
  }
  return true;
}

// ../astro-tractstack/templates/src/utils/compositor/handleClickEvent.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/stores/storykeep.ts
init_define_import_meta_env();

// ../astro-tractstack/node_modules/.pnpm/@nanostores+persistent@1.3.5_nanostores@1.5.5/node_modules/@nanostores/persistent/index.js
init_define_import_meta_env();
var identity = (a) => a;
var storageEngine = {};
var eventsEngine = { addEventListener() {
}, removeEventListener() {
} };
function testSupport() {
  try {
    return typeof localStorage !== "undefined";
  } catch {
    return false;
  }
}
if (testSupport()) {
  storageEngine = localStorage;
}
var windowPersistentEvents = {
  addEventListener(key, listener, restore) {
    window.addEventListener("storage", listener);
    window.addEventListener("pageshow", restore);
  },
  removeEventListener(key, listener, restore) {
    window.removeEventListener("storage", listener);
    window.removeEventListener("pageshow", restore);
  }
};
if (typeof window !== "undefined") {
  eventsEngine = windowPersistentEvents;
}
function persistentAtom(name, initial, opts = {}) {
  let encode = opts.encode || identity;
  let decode = opts.decode || identity;
  let prevValue = storageEngine[name];
  let store = atom(name in storageEngine ? decode(prevValue) : initial);
  let set = store.set;
  store.set = (newValue) => {
    prevValue = encode(newValue);
    if (typeof prevValue === "undefined") {
      delete storageEngine[name];
    } else {
      storageEngine[name] = prevValue;
    }
    set(newValue);
  };
  function listener(e) {
    if (e.key === name) {
      if (e.newValue === null) {
        set(initial);
      } else {
        set(decode(e.newValue));
      }
    } else if (!(name in storageEngine)) {
      set(initial);
    }
  }
  function restore() {
    if (prevValue === storageEngine[name]) return;
    store.set(name in storageEngine ? decode(storageEngine[name]) : initial);
  }
  onMount(store, () => {
    restore();
    if (opts.listen !== false) {
      eventsEngine.addEventListener(name, listener, restore);
      return () => {
        eventsEngine.removeEventListener(name, listener, restore);
      };
    }
  });
  return store;
}

// ../astro-tractstack/templates/src/utils/layout.ts
init_define_import_meta_env();
var currentPaneObserver = null;
var settingsPanelSubscription = null;
var debouncedUpdateListener = null;
function cleanupLayoutObservers() {
  if (currentPaneObserver) {
    currentPaneObserver.disconnect();
    currentPaneObserver = null;
  }
  if (settingsPanelSubscription) {
    settingsPanelSubscription();
    settingsPanelSubscription = null;
  }
  if (debouncedUpdateListener && typeof window !== `undefined`) {
    window.removeEventListener("scroll", debouncedUpdateListener);
    window.removeEventListener("resize", debouncedUpdateListener);
    debouncedUpdateListener = null;
  }
  if (typeof document !== `undefined`) {
    const storykeepHeader = document.getElementById("storykeepHeader");
    if (storykeepHeader) {
      document.body.style.paddingTop = "";
      storykeepHeader.style.position = "";
      storykeepHeader.style.top = "";
    }
  }
}
if (typeof document !== `undefined`) {
  document.addEventListener("astro:before-swap", cleanupLayoutObservers);
}

// ../astro-tractstack/templates/src/stores/storykeep.ts
var fullContentMapStore = atom([]);
var bookingsActiveTabStore = atom("dashboards");
var hasArtpacksStore = map({});
var urlParamsStore = atom({});
var canonicalURLStore = atom("");
var preferredThemeStore = atom("light");
var hasAssemblyAIStore = atom(false);
var codehookMapStore = atom([]);
var pendingHomePageIdStore = atom(null);
var saasModalOpenStore = atom(false);
var sandboxTokenStore = atom(null);
var viewportModeStore = atom("auto");
var viewportKeyStore = map({
  value: "mobile"
});
var isEditingStore = atom(false);
var showAnalyticsStore = atom(false);
var headerPositionStore = atom("normal");
var settingsPanelOpenStore = atom(false);
var addPanelOpenStore = atom(false);
var mobileHeaderFadedStore = atom(false);
var canUndoStore = atom(false);
var canRedoStore = atom(false);
var brandConfigStore = atom(null);
var settingsPanelStore = atom(null);
var stylePanelTargetMemoryStore = atom(
  /* @__PURE__ */ new Map()
);
var styleElementInfoStore = map({
  markdownParentId: null,
  tagName: null,
  overrideNodeId: null,
  className: null
});
var elementStylesMemoryStore = persistentAtom(
  "element-styles-memory:",
  {},
  {
    encode: JSON.stringify,
    decode: JSON.parse
  }
);
var parentStylesMemoryStore = persistentAtom(
  "parent-styles-memory:",
  {
    parentClasses: [],
    bgColour: null
  },
  {
    encode: JSON.stringify,
    decode: JSON.parse
  }
);
var buttonStylesMemoryStore = persistentAtom(
  "button-styles-memory:",
  {
    buttonClasses: {},
    buttonHoverClasses: {}
  },
  {
    encode: JSON.stringify,
    decode: JSON.parse
  }
);
var pendingImageOperationsStore = map({});
var storyFragmentTopicsStore = map({});
var isAdminStore = atom(false);
var viewportSetStore = atom(false);

// ../astro-tractstack/templates/src/utils/compositor/handleClickEvent.ts
function isVisualBreakNode(node) {
  return node.nodeType === "BgPane" && "type" in node && node.type === "visual-break";
}
function isCodeHookPane(node) {
  return node.nodeType === "Pane" && "codeHookTarget" in node;
}
function handleClickEventDefault(node, expanded, parentLayer, minimized) {
  if (!node?.nodeType) return;
  const panelProps = {
    nodeId: node.id
  };
  if (minimized === true) {
    panelProps.minimized = true;
  } else if (expanded) {
    panelProps.expanded = true;
  }
  if (parentLayer !== void 0 && parentLayer !== null) {
    panelProps.layer = parentLayer;
  }
  switch (node.nodeType) {
    case "BgPane": {
      if (isVisualBreakNode(node)) {
        settingsPanelStore.set({
          action: "style-break",
          ...panelProps
        });
      } else {
        console.log("unhandled BgPane type");
        settingsPanelStore.set(null);
      }
      break;
    }
    case "Pane":
      if (isCodeHookPane(node))
        settingsPanelStore.set({
          action: "setup-codehook",
          ...panelProps
        });
      else {
        settingsPanelStore.set({
          action: "style-parent",
          ...panelProps
        });
      }
      break;
    case "Markdown":
      settingsPanelStore.set({
        action: "style-parent",
        ...panelProps
      });
      break;
    case "TagElement": {
      if (!("tagName" in node)) return;
      switch (node.tagName) {
        case "code":
          settingsPanelStore.set({
            action: "style-widget",
            ...panelProps
          });
          break;
        case "p":
        case "h2":
        case "h3":
        case "h4":
        case "h5":
        case "ol":
          styleElementInfoStore.set({
            markdownParentId: node.parentId,
            tagName: node.tagName,
            overrideNodeId: null,
            className: null
          });
          settingsPanelStore.set({
            action: "style-element",
            ...panelProps
          });
          break;
        case "img":
          settingsPanelStore.set({
            action: "style-image",
            ...panelProps
          });
          break;
        case "li":
          settingsPanelStore.set({
            action: "style-li-element",
            ...panelProps
          });
          break;
        case "a":
        case "button":
          settingsPanelStore.set({
            action: "style-link",
            ...panelProps
          });
          break;
        default:
          console.log(`also missed on: ${node.tagName}`);
          settingsPanelStore.set(null);
      }
      break;
    }
    default:
      console.log(`missed on: ${node.nodeType}`, node);
      settingsPanelStore.set(null);
  }
}

// ../astro-tractstack/templates/src/utils/compositor/allowInsert.ts
init_define_import_meta_env();
var allowInsert = (node, tagName, tagNameNew, tagNameAdjacent) => {
  switch (tagName) {
    case "p":
    case "h2":
    case "h3":
    case "h4":
    case "h5":
    case "ul":
    case "ol":
      {
        switch (tagNameNew) {
          case "span":
            return false;
          case "bunny":
          case "yt":
          case "interactiveDisclosure":
          case "belief":
          case "toggle":
          case "identify":
          case "signup":
          case "img":
            return true;
          case "p":
          case "h2":
          case "h3":
          case "h4":
          case "h5":
            if (!tagNameAdjacent) return true;
            switch (tagNameAdjacent) {
              case "p":
              case "h2":
              case "h3":
              case "h4":
              case "h5":
              case "ul":
              case "ol":
                return true;
              default:
                console.log(
                  `miss on allowInsert: tagName:${tagName} tagNameNew:${tagNameNew} tagNameAdjacent:${tagNameAdjacent}`
                );
            }
            break;
          default:
            console.log(
              `miss on allowInsert: tagName:${tagName} tagNameNew:${tagNameNew} tagNameAdjacent:${tagNameAdjacent}`
            );
        }
      }
      break;
    case "li": {
      switch (tagNameNew) {
        case "bunny":
        case "yt":
        case "belief":
        case "interactiveDisclosure":
        case "toggle":
        case "identify":
        case "signup":
          return false;
        case "img":
          if (node.tagNameCustom === `img` && tagNameAdjacent !== `ul`)
            return true;
          return false;
        case "p":
        case "h2":
        case "h3":
        case "h4":
        case "h5":
          if (node.tagNameCustom && [`p`, `h2`, `h3`, `h4`, `h5`].includes(node.tagNameCustom))
            return true;
          return false;
        default:
          console.log(
            `miss on allowInsert: tagName:${tagName} tagNameNew:${tagNameNew} tagNameAdjacent:${tagNameAdjacent}`
          );
      }
      break;
    }
    default:
      return false;
  }
  return false;
};
var allowInsert_default = allowInsert;

// ../astro-tractstack/templates/src/constants.ts
init_define_import_meta_env();
var reservedSlugs = [
  `api`,
  `privacy`,
  `terms`,
  `collections`,
  `create`,
  `edit`,
  `concierge`,
  `context`,
  `products`,
  `storykeep`,
  `cart`,
  `404`,
  `transcribe`,
  `sitemap`,
  `sandbox`,
  `robots`,
  `llm`,
  `custom`,
  `media`,
  `codehooks`
];

// ../astro-tractstack/templates/src/stores/nodesHistory.ts
init_define_import_meta_env();
var VERBOSE = false;
var KEYED_MERGE_WINDOW = 2e3;
var NodesHistory = class {
  history = atom([]);
  headIndex = atom(0);
  // Set when an undo or redo step throws. History is then frozen: the other
  // steps were recorded on a tree this one no longer leaves behind.
  replayFailed = atom(false);
  _ctx;
  _maxBuffer;
  lastPatchTime = 0;
  // True from an action's first patch until the tick ends: the patches one
  // action records in a row form one entry.
  _actionOpen = false;
  // The key the newest entry was started with, if any.
  _lastKey = null;
  constructor(ctx, maxBuffer) {
    this._ctx = ctx;
    this._maxBuffer = maxBuffer;
  }
  canUndo() {
    return !this.replayFailed.get() && this.history.get().length > 0 && this.headIndex.get() < this.history.get().length;
  }
  canRedo() {
    return !this.replayFailed.get() && this.history.get().length > 0 && this.headIndex.get() > 0;
  }
  // One undo step per user action. A patch joins the newest entry when the
  // same action recorded that entry earlier in this tick, or when both carry
  // the same key (a text commit on the same block) and follow each other
  // within KEYED_MERGE_WINDOW. merge: false always starts a new entry.
  addPatch(patch, options) {
    const now = Date.now();
    const atTip = this.headIndex.get() === 0 && this.history.get().length > 0;
    const sameAction = this._actionOpen;
    const sameKey = options?.key !== void 0 && options.key === this._lastKey && now - this.lastPatchTime < KEYED_MERGE_WINDOW;
    const shouldMerge = options?.merge !== false && atTip && (sameAction || sameKey);
    if (!this._actionOpen) {
      this._actionOpen = true;
      queueMicrotask(() => {
        this._actionOpen = false;
      });
    }
    if (shouldMerge) {
      if (VERBOSE) console.log("[History] Merging patch into the newest entry");
      const currentHistory = [...this.history.get()];
      const previousPatch = currentHistory[0];
      const mergedPatch = {
        op: 2 /* REPLACE */,
        // Merged operations are generally treated as complex replacements
        undo: (ctx) => {
          patch.undo(ctx);
          previousPatch.undo(ctx);
        },
        redo: (ctx) => {
          previousPatch.redo(ctx);
          patch.redo(ctx);
        }
      };
      currentHistory[0] = mergedPatch;
      this.history.set(currentHistory);
    } else {
      if (VERBOSE) console.log("[History] Pushing new patch");
      const newHistory = [
        patch,
        ...this.history.get().slice(this.headIndex.get())
      ];
      if (newHistory.length > this._maxBuffer) {
        newHistory.pop();
      }
      this.headIndex.set(0);
      this.history.set(newHistory);
      this._lastKey = options?.key ?? null;
    }
    this.lastPatchTime = now;
  }
  undo() {
    if (!this.canUndo()) return;
    const index = this.headIndex.get();
    try {
      this.history.get()[index].undo(this._ctx);
    } catch (error) {
      console.error("[History] Undo failed; history is frozen.", error);
      this.replayFailed.set(true);
      return;
    }
    this.headIndex.set(index + 1);
  }
  redo() {
    if (!this.canRedo()) return;
    const index = this.headIndex.get();
    try {
      this.history.get()[index - 1].redo(this._ctx);
    } catch (error) {
      console.error("[History] Redo failed; history is frozen.", error);
      this.replayFailed.set(true);
      return;
    }
    this.headIndex.set(index - 1);
  }
  clearHistory() {
    this.history.set([]);
    this.headIndex.set(0);
    this.replayFailed.set(false);
    this.lastPatchTime = 0;
    this._actionOpen = false;
    this._lastKey = null;
  }
};

// ../astro-tractstack/templates/src/utils/compositor/nodesHelper.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/compositor/TemplateNodes.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/compositor/typeGuards.ts
init_define_import_meta_env();
var isContextPaneNode = (node) => {
  return Boolean(
    node?.nodeType === "Pane" && "isContextPane" in node && typeof node.isContextPane === "boolean" && node.isContextPane
  );
};
function hasTagName(node) {
  return node !== null && node !== void 0 && "tagName" in node;
}
function isDefined(node) {
  return node !== null && node !== void 0;
}
function isValidTag(tagName) {
  const validTags = [
    "modal",
    "parent",
    "p",
    "h2",
    "h3",
    "h4",
    "img",
    "li",
    "ol",
    "ul",
    "signup",
    "yt",
    "bunny",
    "belief",
    "interactiveDisclosure",
    "identify",
    "toggle",
    "code"
  ];
  return validTags.includes(tagName);
}
function toTag(str) {
  return isValidTag(str) ? str : null;
}
function hasButtonPayload(node) {
  return "tagName" in node && (node.tagName === "a" || node.tagName === "button") && "buttonPayload" in node && node.buttonPayload !== void 0;
}
function isGridLayoutNode(node) {
  return node?.nodeType === "GridLayoutNode";
}

// ../astro-tractstack/templates/src/utils/safeUrl.ts
init_define_import_meta_env();
var MAX_LOCAL_PATH_LENGTH = 2048;
var LOCAL_BASE = "http://local.invalid";
var LOCAL_ORIGIN = new URL(LOCAL_BASE).origin;
var SAFE_HREF_PROTOCOLS = ["http:", "https:", "mailto:", "tel:"];
var CONTROL_CHARS = /[\u0000-\u001F\u007F]/;
function safeLocalPath(value, fallback = "/") {
  if (typeof value !== "string" || value.length > MAX_LOCAL_PATH_LENGTH) {
    return fallback;
  }
  if (CONTROL_CHARS.test(value) || value.includes("\\")) return fallback;
  if (!value.startsWith("/") || value.startsWith("//")) return fallback;
  let parsed;
  try {
    parsed = new URL(value, LOCAL_BASE);
  } catch {
    return fallback;
  }
  if (parsed.origin !== LOCAL_ORIGIN) return fallback;
  const result = parsed.pathname + parsed.search + parsed.hash;
  if (result.startsWith("//")) return fallback;
  return result;
}
function safeHref(value, fallback = "#") {
  if (typeof value !== "string") return fallback;
  const trimmed = value.trim();
  try {
    if (SAFE_HREF_PROTOCOLS.includes(new URL(trimmed).protocol)) {
      return trimmed;
    }
    return fallback;
  } catch {
  }
  if (trimmed.startsWith("#")) {
    return CONTROL_CHARS.test(trimmed) ? fallback : trimmed;
  }
  return safeLocalPath(trimmed, fallback);
}

// ../astro-tractstack/templates/src/utils/compositor/textShortcuts.ts
init_define_import_meta_env();
var WIKI = /\[\[([^[\]]+)\]\]/y;
var LINK = /\[([^[\]]+)\]\(([^()\s]+)\)/y;
var isSpace = (char) => char === void 0 || /\s/.test(char);
function starRun(text, index) {
  let length = 0;
  while (text[index + length] === "*") length++;
  return length;
}
function scanShortcuts(text, offset = 0) {
  const matches = [];
  let i = 0;
  while (i < text.length) {
    const char = text[i];
    if (char === "[") {
      WIKI.lastIndex = i;
      LINK.lastIndex = i;
      const wiki = WIKI.exec(text);
      const link = wiki ? null : LINK.exec(text);
      const found = wiki || link;
      if (found) {
        matches.push({
          kind: wiki ? "wiki" : "link",
          raw: found[0],
          start: offset + i,
          end: offset + i + found[0].length,
          inner: found[1],
          innerStart: offset + i + (wiki ? 2 : 1),
          href: wiki ? void 0 : found[2],
          children: []
        });
        i += found[0].length;
        continue;
      }
      i++;
      continue;
    }
    if (char === "*") {
      const run = starRun(text, i);
      const close = run <= 2 && !isSpace(text[i + run]) ? findClosingRun(text, i + run + 1, run) : -1;
      if (close !== -1) {
        const inner = text.slice(i + run, close);
        matches.push({
          kind: run === 2 ? "strong" : "em",
          raw: text.slice(i, close + run),
          start: offset + i,
          end: offset + close + run,
          inner,
          innerStart: offset + i + run,
          children: scanShortcuts(inner, offset + i + run)
        });
        i = close + run;
        continue;
      }
      i += run;
      continue;
    }
    i++;
  }
  return matches;
}
function findClosingRun(text, from, run) {
  let i = from;
  while (i < text.length) {
    if (text[i] !== "*") {
      i++;
      continue;
    }
    const length = starRun(text, i);
    if (length === run && !isSpace(text[i - 1])) return i;
    i += length;
  }
  return -1;
}
function buildSegments(text, base, matches, convert) {
  const segments = [];
  const addText = (copy) => {
    if (!copy) return;
    const previous = segments[segments.length - 1];
    if (previous && previous.type === "text") previous.copy += copy;
    else segments.push({ type: "text", copy });
  };
  let at = base;
  for (const match of matches) {
    addText(text.slice(at - base, match.start - base));
    const converted = convert(match);
    if (match.kind === "link" || match.kind === "wiki") {
      if (converted) {
        segments.push({
          type: "link",
          href: match.href ?? "#",
          copy: match.inner
        });
      } else {
        addText(match.raw);
      }
    } else {
      const inside = buildSegments(
        match.inner,
        match.innerStart,
        match.children,
        convert
      );
      if (converted) {
        segments.push({ type: match.kind, children: inside });
      } else {
        const delimiter = match.raw.slice(0, match.innerStart - match.start);
        addText(delimiter);
        for (const segment of inside) {
          if (segment.type === "text") addText(segment.copy);
          else segments.push(segment);
        }
        addText(delimiter);
      }
    }
    at = match.end;
  }
  addText(text.slice(at - base));
  return segments;
}
function convertShortcuts(text) {
  return buildSegments(text, 0, scanShortcuts(text), () => true);
}

// ../astro-tractstack/templates/src/utils/compositor/nodesHelper.ts
var newTextNode = (copy, parentId) => ({
  id: ulid(),
  nodeType: "TagElement",
  tagName: "text",
  parentId,
  copy
});
function segmentsToNodes(segments, parentId) {
  return segments.flatMap((segment) => {
    if (segment.type === "text") return [newTextNode(segment.copy, parentId)];
    const node = {
      id: ulid(),
      nodeType: "TagElement",
      tagName: segment.type === "link" ? "a" : segment.type,
      parentId
    };
    if (segment.type === "link") {
      node.href = safeHref(segment.href);
      return [node, newTextNode(segment.copy, node.id)];
    }
    return [node, ...segmentsToNodes(segment.children, node.id)];
  });
}
function removeFromArray(arr, id) {
  return arr.filter((item) => item !== id);
}
function insertAt(arr, id, index) {
  const result = removeFromArray(arr, id);
  result.splice(Math.max(0, Math.min(index, result.length)), 0, id);
  return result;
}
function placeNodeInContext(ctx, nodeId, fromParentId, toParentId, index) {
  const parentNodes = new Map(ctx.parentNodes.get());
  const fromList = parentNodes.get(fromParentId);
  if (fromList) {
    parentNodes.set(fromParentId, removeFromArray(fromList, nodeId));
  }
  parentNodes.set(
    toParentId,
    insertAt(parentNodes.get(toParentId) || [], nodeId, index)
  );
  ctx.parentNodes.set(parentNodes);
  const node = ctx.allNodes.get().get(nodeId);
  if (node && node.parentId !== toParentId) {
    const allNodes = new Map(ctx.allNodes.get());
    allNodes.set(nodeId, { ...node, parentId: toParentId });
    ctx.allNodes.set(allNodes);
  }
}

// ../astro-tractstack/templates/src/utils/compositor/htmlAst.ts
init_define_import_meta_env();
var VERBOSE2 = false;
var logger = {
  log: (...args) => VERBOSE2 && console.log("[htmlAst]", ...args),
  error: (...args) => console.error("[htmlAst]", ...args),
  group: (label) => VERBOSE2 && console.group(`[htmlAst] ${label}`),
  groupEnd: () => VERBOSE2 && console.groupEnd()
};
var StyleRegistry = class {
  classMap;
  ruleMap;
  constructor(classMap, ruleMap) {
    this.classMap = classMap;
    this.ruleMap = ruleMap;
  }
  lookupClass(className) {
    return this.classMap[className] || className;
  }
  getRuleBody(className) {
    const hashString = this.classMap[className];
    if (!hashString) return void 0;
    const hashes = hashString.split(/\s+/);
    for (const hash of hashes) {
      if (this.ruleMap[hash]) {
        return this.ruleMap[hash];
      }
    }
    return void 0;
  }
};
async function htmlToHtmlAst(html, userCss) {
  logger.group(`htmlToHtmlAst Trace:`);
  logger.log("Input HTML:", html);
  const sandboxToken = sandboxTokenStore.get();
  let res;
  try {
    res = await fetch("/api/css", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        ...sandboxToken && { "X-Sandbox-Token": sandboxToken }
      },
      body: JSON.stringify({ html, css: userCss })
    });
  } catch (e) {
    throw new Error(
      `Could not compile the styles: ${e instanceof Error ? e.message : String(e)}`
    );
  }
  const data = await res.json().catch(() => null);
  if (!data?.success) {
    throw new Error(
      `Could not compile the styles: ${data?.error || `HTTP ${res.status}`}`
    );
  }
  const apiResult = {
    css: data.css,
    viewportCss: data.viewportCss,
    classMap: data.classMap,
    ruleMap: data.ruleMap
  };
  const styleRegistry = new StyleRegistry(
    apiResult.classMap,
    apiResult.ruleMap
  );
  const editableRegistry = {};
  const parser = new DOMParser();
  const doc = parser.parseFromString(html, "text/html");
  const tree = Array.from(doc.body.children).map(
    (child) => processNode(child, styleRegistry, editableRegistry)
  );
  return {
    css: apiResult.css,
    viewportCss: apiResult.viewportCss,
    tree,
    editableElements: editableRegistry
  };
}
function rehydrateChildrenFromHtml(html) {
  logger.group("rehydrateChildrenFromHtml");
  const editableRegistry = {};
  const div = document.createElement("div");
  div.innerHTML = html;
  const nodes = Array.from(div.childNodes).map((child) => {
    if (child.nodeType === Node.ELEMENT_NODE)
      return processRehydratedNode(child, editableRegistry);
    if (child.nodeType === Node.TEXT_NODE && child.textContent)
      return { tag: "text", text: child.textContent };
    return null;
  }).filter((n) => n !== null);
  logger.log(
    `Rehydration Complete. Assets synced: ${Object.keys(editableRegistry).length}`
  );
  logger.groupEnd();
  return nodes;
}
var escapeText = (text) => text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
var escapeAttribute = (value) => value.replace(/&/g, "&amp;").replace(/"/g, "&quot;");
function serializeAstToHtml(nodes) {
  const voidTags = /* @__PURE__ */ new Set([
    "area",
    "base",
    "br",
    "col",
    "embed",
    "hr",
    "img",
    "input",
    "link",
    "meta",
    "param",
    "source",
    "track",
    "wbr"
  ]);
  return nodes.map((node) => {
    if (node.tag === "text") return escapeText(node.text || "");
    const attrs = Object.entries(node.attrs || {}).map(([key, value]) => `${key}="${escapeAttribute(value)}"`).join(" ");
    const idAttr = node.id ? `data-ast-id="${escapeAttribute(node.id)}"` : "";
    const space = attrs || idAttr ? " " : "";
    const combinedAttrs = [idAttr, attrs].filter(Boolean).join(" ");
    const openTag = `<${node.tag}${space}${combinedAttrs}>`;
    if (voidTags.has(node.tag)) return openTag;
    const children = node.children ? serializeAstToHtml(node.children) : "";
    return `${openTag}${children}</${node.tag}>`;
  }).join("");
}
function extractMetadataFromNode(el, astId, registry) {
  logger.group(`extractMetadataFromNode Trace: ${astId}`);
  const tagName = el.tagName.toLowerCase();
  const classList = Array.from(el.classList);
  logger.log(`Target: <${tagName}> | Classes:`, classList);
  const getIdentity = () => ({
    fileId: el.getAttribute("data-file-id") || void 0,
    collection: el.getAttribute("data-collection") || void 0,
    image: el.getAttribute("data-image") || void 0
  });
  if (tagName === "img") {
    const imgEl = el;
    const meta = {
      astId,
      tagName,
      src: imgEl.getAttribute("src") || "",
      srcSet: imgEl.getAttribute("srcset") || void 0,
      alt: imgEl.getAttribute("alt") || "",
      ...getIdentity()
    };
    logger.log(`[Discovery] MATCH: <img> tag`, meta);
    logger.groupEnd();
    return meta;
  }
  if (tagName === "a") {
    const anchorEl = el;
    const meta = {
      astId,
      tagName,
      href: anchorEl.getAttribute("href") || "",
      // Links can now carry button-like payloads (e.g. video triggers)
      buttonPayload: {
        callbackPayload: el.getAttribute("data-callback") || "",
        isExternalUrl: el.getAttribute("data-external") === "true",
        bunnyPayload: el.getAttribute("data-bunny-payload") ? JSON.parse(el.getAttribute("data-bunny-payload")) : void 0
      }
    };
    logger.log(`[Discovery] MATCH: <a> tag`, meta);
    logger.groupEnd();
    return meta;
  }
  if (tagName === "button") {
    const meta = {
      astId,
      tagName,
      buttonPayload: {
        callbackPayload: el.getAttribute("data-callback") || "",
        isExternalUrl: el.getAttribute("data-external") === "true",
        bunnyPayload: el.getAttribute("data-bunny-payload") ? JSON.parse(el.getAttribute("data-bunny-payload")) : void 0
      }
    };
    logger.log(`[Discovery] MATCH: <button> tag`, meta);
    logger.groupEnd();
    return meta;
  }
  let bgImageUrl = "";
  const inlineBg = el.style.backgroundImage;
  if (inlineBg && inlineBg !== "none") {
    const match = inlineBg.match(/url\(["']?(.*?)["']?\)/);
    if (match) {
      bgImageUrl = match[1];
      logger.log(`[Discovery] Found inline background-image: ${bgImageUrl}`);
    }
  }
  if (!bgImageUrl && registry) {
    for (const cls of classList) {
      const ruleBody = registry.getRuleBody(cls);
      if (ruleBody) {
        const urlMatch = ruleBody.match(
          /background-image:\s*url\(["']?(.*?)["']?\)/
        );
        if (urlMatch) {
          bgImageUrl = urlMatch[1];
          logger.log(
            `[Discovery] SUCCESS: Found background image in class "${cls}": ${bgImageUrl}`
          );
          break;
        }
      }
    }
  }
  if (bgImageUrl) {
    const meta = {
      astId,
      tagName,
      src: bgImageUrl,
      isCssBackground: true,
      ...getIdentity()
    };
    logger.groupEnd();
    return meta;
  }
  logger.log(`[Discovery] REJECTED: No managed capabilities found.`);
  logger.groupEnd();
  return null;
}
function processNode(el, registry, editableRegistry) {
  const tagName = el.tagName.toLowerCase();
  const isTextEditable = [
    "p",
    "h1",
    "h2",
    "h3",
    "h4",
    "h5",
    "h6",
    "li"
  ].includes(tagName);
  const metadataCheck = extractMetadataFromNode(el, "temp", registry);
  const isIdentifiableAsset = !!metadataCheck;
  const existingId = el.getAttribute("data-ast-id");
  let id = existingId || void 0;
  if (!id && (isTextEditable || isIdentifiableAsset)) {
    id = `ast-${ulid().toLowerCase()}`;
  }
  if (id && isIdentifiableAsset) {
    const finalMetadata = extractMetadataFromNode(el, id, registry);
    if (finalMetadata) {
      editableRegistry[id] = finalMetadata;
    }
  }
  const attrs = {};
  const allowedAttributes = [
    "style",
    "src",
    "srcset",
    "alt",
    "href",
    "target",
    "type",
    "value",
    "placeholder",
    "data-file-id",
    "data-collection",
    "data-image",
    "data-callback",
    "data-external",
    "data-bunny-payload"
  ];
  if (el.hasAttributes()) {
    for (const attr of Array.from(el.attributes)) {
      if (attr.name === "class") {
        const tokens = attr.value.split(/\s+/).flatMap((c) => registry.lookupClass(c).split(/\s+/));
        attrs["class"] = Array.from(new Set(tokens.filter(Boolean))).join(" ");
      } else if (allowedAttributes.includes(attr.name)) {
        logger.log(
          `Keeping attribute on <${tagName}>:`,
          attr.name,
          "=",
          attr.value
        );
        attrs[attr.name] = attr.value;
      }
    }
  }
  const children = Array.from(el.childNodes).map((child) => {
    if (child.nodeType === Node.ELEMENT_NODE) {
      return processNode(child, registry, editableRegistry);
    }
    if (child.nodeType === Node.TEXT_NODE) {
      const cleanedText = child.textContent?.replace(/\s+/g, " ");
      if (cleanedText) {
        return {
          tag: "text",
          text: cleanedText,
          id: isTextEditable ? `ast-${ulid().toLowerCase()}` : void 0
        };
      }
    }
    return null;
  }).filter((n) => n !== null);
  return { tag: tagName, attrs, children, id };
}
function processRehydratedNode(el, editableRegistry) {
  const tagName = el.tagName.toLowerCase();
  const id = el.getAttribute("data-ast-id") || void 0;
  if (id) {
    const metadata = extractMetadataFromNode(el, id);
    if (metadata) {
      editableRegistry[id] = metadata;
    }
  } else {
    const capabilityMeta = extractMetadataFromNode(
      el,
      `rehydrated-${ulid().toLowerCase()}`
    );
    if (capabilityMeta) {
      editableRegistry[capabilityMeta.astId] = capabilityMeta;
    }
  }
  const attrs = {};
  const allowedAttributes = [
    "class",
    "style",
    "src",
    "srcset",
    "alt",
    "href",
    "target",
    "type",
    "value",
    "placeholder",
    "data-file-id",
    "data-collection",
    "data-image",
    "data-callback",
    "data-external",
    "data-bunny-payload"
  ];
  if (el.hasAttributes()) {
    for (const attr of Array.from(el.attributes)) {
      if (allowedAttributes.includes(attr.name)) {
        attrs[attr.name] = attr.value;
      }
    }
  }
  const children = Array.from(el.childNodes).map((child) => {
    if (child.nodeType === Node.ELEMENT_NODE)
      return processRehydratedNode(child, editableRegistry);
    if (child.nodeType === Node.TEXT_NODE) {
      const cleanedText = child.textContent?.replace(/\s+/g, " ");
      if (cleanedText) {
        return { tag: "text", text: cleanedText };
      }
    }
    return null;
  }).filter((n) => n !== null);
  return { tag: tagName, attrs, children, id };
}
async function regenerateCreativePane(originalPayload, astId, updates) {
  const deepClone = (obj) => JSON.parse(JSON.stringify(obj));
  const tree = deepClone(originalPayload.tree);
  let css = originalPayload.css;
  const findAndPatchNode = (nodes) => {
    for (const node of nodes) {
      if (node.id === astId) return node;
      if (node.children) {
        const found = findAndPatchNode(node.children);
        if (found) return found;
      }
    }
    return null;
  };
  const targetNode = findAndPatchNode(tree);
  if (targetNode) {
    if (!targetNode.attrs) targetNode.attrs = {};
    if (updates.fileId) {
      targetNode.attrs["data-file-id"] = updates.fileId;
    } else if (updates.src !== void 0) {
      delete targetNode.attrs["data-file-id"];
    }
    if (updates.collection) {
      targetNode.attrs["data-collection"] = updates.collection;
    } else if (updates.collection === null) {
      delete targetNode.attrs["data-collection"];
    }
    if (updates.image) {
      targetNode.attrs["data-image"] = updates.image;
    } else if (updates.image === null) {
      delete targetNode.attrs["data-image"];
    }
    if (updates.src && updates.tagName === "img") {
      targetNode.attrs.src = updates.src;
      if (updates.srcSet) {
        targetNode.attrs.srcset = updates.srcSet;
      } else {
        delete targetNode.attrs.srcset;
      }
    }
    if (updates.alt !== void 0) {
      targetNode.attrs.alt = updates.alt;
    }
    if (updates.href && updates.tagName === "a") {
      targetNode.attrs.href = updates.href;
    }
    if (updates.buttonPayload) {
      const { callbackPayload, isExternalUrl, bunnyPayload } = updates.buttonPayload;
      if (callbackPayload) targetNode.attrs["data-callback"] = callbackPayload;
      if (isExternalUrl !== void 0)
        targetNode.attrs["data-external"] = String(isExternalUrl);
      if (bunnyPayload)
        targetNode.attrs["data-bunny-payload"] = JSON.stringify(bunnyPayload);
    }
    if (updates.isCssBackground && updates.src) {
      let currentStyle = targetNode.attrs["style"] || "";
      currentStyle = currentStyle.replace(/background-image:\s*url\([^)]+\);?/gi, "").trim();
      const newBgRule = `background-image: url('${updates.src}');`;
      targetNode.attrs["style"] = currentStyle ? `${currentStyle} ${newBgRule}` : newBgRule;
    }
  }
  const html = serializeAstToHtml(tree);
  const newPayload = await htmlToHtmlAst(html, css);
  if (originalPayload.editableElements) {
    for (const [id, originalMeta] of Object.entries(
      originalPayload.editableElements
    )) {
      if (newPayload.editableElements[id]) {
        if (originalMeta.base64Data) {
          newPayload.editableElements[id].base64Data = originalMeta.base64Data;
        }
        if (originalMeta.fileId && !newPayload.editableElements[id].fileId) {
          newPayload.editableElements[id].fileId = originalMeta.fileId;
        }
      }
    }
  }
  if (newPayload.editableElements[astId]) {
    newPayload.editableElements[astId] = {
      ...newPayload.editableElements[astId],
      ...updates
    };
  }
  return newPayload;
}
function extractFileIdsFromAst(payload) {
  if (VERBOSE2) logger.group("extractFileIdsFromAst");
  const fileIds = /* @__PURE__ */ new Set();
  const elements = payload.editableElements || {};
  Object.values(elements).forEach((meta) => {
    if (meta.fileId) {
      fileIds.add(meta.fileId);
    }
  });
  const results = Array.from(fileIds);
  if (VERBOSE2) {
    logger.log(`Found ${results.length} unique file IDs:`, results);
    logger.groupEnd();
  }
  return results;
}

// ../astro-tractstack/templates/src/utils/compositor/nodesMarkdownGenerator.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/compositor/markdownCopy.ts
init_define_import_meta_env();
var PANE_HEADING_TAGS = ["h2", "h3", "h4"];
function paneHeadingTag(level) {
  return PANE_HEADING_TAGS[Math.min(4, Math.max(2, level)) - 2];
}
var ORDERED_ITEM = /^\d+\.\s+(?:(#{1,6})\s+)?(.*)$/;
var IMAGE_ITEM = /^\* !\[(.*?)\]\((.*?)\)$/;
var BULLET_ITEM = /^[-*+]\s+(.*)$/;
var HEADING = /^(#{1,6})\s+(.*)$/;
function parseMarkdownCopy(markdown) {
  const blocks = [];
  let openList = null;
  const addItem = (ordered, item) => {
    if (!openList || openList.ordered !== ordered) {
      openList = { ordered, items: [] };
      blocks.push({ type: "list", ...openList });
    }
    openList.items.push(item);
  };
  const lines = markdown.split(/\r?\n/).map((line) => line.trim());
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (!line) {
      if (i + 1 < lines.length && !lines[i + 1]) {
        openList = null;
        i++;
      }
      continue;
    }
    let match;
    if (match = ORDERED_ITEM.exec(line)) {
      addItem(true, {
        type: "text",
        ...match[1] && { headingTag: paneHeadingTag(match[1].length) },
        segments: convertShortcuts(match[2])
      });
    } else if (match = IMAGE_ITEM.exec(line)) {
      addItem(false, { type: "image", alt: match[1], src: match[2] });
    } else if (match = BULLET_ITEM.exec(line)) {
      addItem(false, { type: "text", segments: convertShortcuts(match[1]) });
    } else if (match = HEADING.exec(line)) {
      openList = null;
      blocks.push({
        type: "heading",
        tag: paneHeadingTag(match[1].length),
        segments: convertShortcuts(match[2])
      });
    } else {
      openList = null;
      blocks.push({ type: "paragraph", segments: convertShortcuts(line) });
    }
  }
  return blocks;
}

// ../astro-tractstack/templates/src/utils/compositor/nodesMarkdownGenerator.ts
var hasWidgetChildren = (nodeId, ctx) => {
  const node = ctx.allNodes.get().get(nodeId);
  if (!node) return false;
  let hasWidgets = "tagName" in node && node?.tagName === "code";
  ctx.getChildNodeIDs(nodeId).forEach((childNodeId) => {
    const hasAny = hasWidgetChildren(childNodeId, ctx);
    if (hasAny) {
      hasWidgets = hasAny;
    }
  });
  return hasWidgets;
};
var hasImgChildren = (nodeId, ctx) => {
  const node = ctx.allNodes.get().get(nodeId);
  if (!node) return false;
  let hasImgs = "tagName" in node && node?.tagName === "img";
  ctx.getChildNodeIDs(nodeId).forEach((childNodeId) => {
    const hasAny = hasImgChildren(childNodeId, ctx);
    if (hasAny) {
      hasImgs = hasAny;
    }
  });
  return hasImgs;
};
var MarkdownGenerator = class {
  _ctx;
  _listIdx = 0;
  constructor(ctx) {
    this._ctx = ctx;
  }
  reset() {
    this._listIdx = 0;
  }
  markdownFragmentToMarkdown(nodeId) {
    const node = this._ctx.allNodes.get().get(nodeId);
    if (!node || node.nodeType !== "Markdown") return "";
    const childrenMarkdown = (this._ctx.getChildNodeIDs(nodeId) || []).map((child) => this.flatNodeToMarkdown(child)).join("");
    return childrenMarkdown;
  }
  flatNodeToMarkdown(nodeId) {
    const node = this._ctx.allNodes.get().get(nodeId);
    if (!node) return "";
    const children = this._ctx.getChildNodeIDs(nodeId);
    const childrenMarkdown = (children || []).map((child) => this.flatNodeToMarkdown(child)).join("");
    let type = node.nodeType;
    if ("tagName" in node) {
      type = node.tagName;
    }
    switch (type) {
      case "h2":
        return `## ${childrenMarkdown}

`;
      case "h3":
        return `### ${childrenMarkdown}

`;
      case "h4":
        return `#### ${childrenMarkdown}

`;
      case "p":
        return `${childrenMarkdown}

`;
      case "em":
        return ` *${childrenMarkdown}* `;
      case "strong":
        return `**${childrenMarkdown}**`;
      case "a":
        return `[${childrenMarkdown}](${node?.href})`;
      case "code":
        return `* \`${node?.copy || ""}\`
`;
      case "text":
        return node?.copy || "";
      // Return the actual text content
      case "ul":
      case "ol":
        this._listIdx = 0;
        return childrenMarkdown;
      case "img":
        return `* ![${node?.alt}](${node?.fileId})

`;
      case "li": {
        if (hasWidgetChildren(nodeId, this._ctx) || hasImgChildren(nodeId, this._ctx)) {
          return childrenMarkdown;
        }
        this._listIdx++;
        const listStr = `${this._listIdx}. ${childrenMarkdown}
`;
        return listStr;
      }
      default:
        return childrenMarkdown;
    }
  }
  // The nodes of pasted Markdown copy, each parent before its children.
  markdownToFlatNodes(markdown, parentId) {
    const nodes = [];
    const createNode = (tagName, parentId2, additionalProps = {}) => {
      const node = {
        id: ulid(),
        tagName,
        nodeType: "TagElement",
        parentId: parentId2,
        ...additionalProps
      };
      nodes.push(node);
      return node;
    };
    const addInline = (segments, parentId2) => nodes.push(...segmentsToNodes(segments, parentId2));
    for (const block of parseMarkdownCopy(markdown)) {
      if (block.type === "heading") {
        addInline(block.segments, createNode(block.tag, parentId).id);
      } else if (block.type === "paragraph") {
        addInline(block.segments, createNode("p", parentId).id);
      } else {
        const list = createNode(block.ordered ? "ol" : "ul", parentId);
        for (const item of block.items) {
          if (item.type === "image") {
            const liNode = createNode("li", list.id);
            createNode("img", liNode.id, {
              alt: item.alt,
              src: item.src || "/static.jpg"
            });
          } else {
            const liNode = createNode(
              "li",
              list.id,
              block.ordered ? { tagNameCustom: item.headingTag || "p" } : {}
            );
            addInline(item.segments, liNode.id);
          }
        }
      }
    }
    return nodes;
  }
};

// ../astro-tractstack/templates/src/utils/compositor/unwrapPlan.ts
init_define_import_meta_env();
var isText = (node) => !!node && node.nodeType === "TagElement" && node.tagName === "text";
function unwrapPlan(allNodes, parentNodes, nodeId) {
  const wrapper = allNodes.get(nodeId);
  if (!wrapper || !wrapper.parentId) return null;
  const parentId = wrapper.parentId;
  const siblings = parentNodes.get(parentId) || [];
  const index = siblings.indexOf(nodeId);
  if (index === -1) return null;
  const lifted = parentNodes.get(nodeId) || [];
  const changed = /* @__PURE__ */ new Map();
  for (const id of lifted) {
    const child = allNodes.get(id);
    if (child) changed.set(id, { ...child, parentId });
  }
  const current = (id) => changed.get(id) || allNodes.get(id);
  const merged = [
    ...siblings.slice(0, index),
    ...lifted,
    ...siblings.slice(index + 1)
  ];
  const remove = [nodeId];
  let at = Math.max(index - 1, 0);
  let last = Math.min(index + lifted.length, merged.length - 1);
  while (at < last) {
    const left = current(merged[at]);
    const right = current(merged[at + 1]);
    if (isText(left) && isText(right)) {
      changed.set(left.id, {
        ...left,
        copy: (left.copy || "") + (right.copy || "")
      });
      changed.delete(right.id);
      remove.push(right.id);
      merged.splice(at + 1, 1);
      last--;
    } else {
      at++;
    }
  }
  return { parentId, children: merged, set: [...changed.values()], remove };
}

// ../astro-tractstack/templates/src/utils/compositor/striping.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/compositor/breakColours.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/constants/shapes.ts
init_define_import_meta_env();
var SvgBreaks = {
  kCzcut1: {
    viewBox: [1e3, 101],
    path: `m 1000,97.5 v 5.25 H 0 C 0,68.5 0,34.25 0,0 c 1.81,0.17 3.61,0.34 5.42,0.5 5.75,0.51 11.54,0.24 17.29,1.18 3.35,0.55 6.81,0.5 10.22,0.52 1.84,0 3.53,0.62 5.29,0.8 2.85,0.3 5.74,0.22 8.61,0.45 2.12,0.17 4.21,0.65 6.33,0.84 2.2,0.2 4.41,0.21 6.61,0.33 1.5,0.08 2.99,0.18 4.48,0.34 5.19,0.58 10.38,1.13 15.56,1.81 4.09,0.54 8.32,-0.31 12.31,1.25 0.22,0.08 0.5,0 0.75,0.01 3.91,0.15 7.88,-0.05 11.71,0.58 2.81,0.47 5.58,0.57 8.38,0.78 4.95,0.37 9.9,0.85 14.86,1.21 2.49,0.18 5,0.13 7.48,0.34 1.77,0.15 3.51,0.77 5.26,0.78 4.25,0.04 8.44,0.37 12.65,1 3.98,0.59 8.09,0.24 12.07,0.84 1.89,0.28 3.76,0.64 5.68,0.72 2.83,0.12 5.72,-0.06 8.47,0.48 3.86,0.75 7.74,0.51 11.59,0.91 2.14,0.22 4.27,0.56 6.4,0.85 0.45,0.06 0.91,0.14 1.36,0.16 4.84,0.18 9.67,0.18 14.47,1.03 5.04,0.89 10.19,0.31 15.3,1.31 4.58,0.9 9.37,0.48 14.07,1.22 4.45,0.7 9.02,0.41 13.52,1.21 4.27,0.77 8.66,0.86 13,1.28 4.64,0.45 9.3,0.53 13.93,1.35 3.56,0.64 7.23,0.43 10.85,1.05 4.35,0.75 8.86,0.33 13.25,1.34 2.53,0.58 5.28,0.16 7.81,0.74 4.52,1.03 9.16,0.56 13.69,1.69 3.97,0.99 8.17,0.47 12.28,1.21 4.29,0.78 8.75,0.26 13.11,1.31 3.6,0.86 7.4,0.86 11.1,1.36 3.49,0.47 7.02,0.38 10.48,1.2 2.16,0.51 4.58,0.03 6.68,0.66 2.42,0.72 4.84,0.59 7.26,0.87 0.7,0.08 1.4,0.19 2.11,0.27 4.98,0.63 9.96,1.3 14.95,1.88 3.57,0.42 7.18,0.56 10.73,1.11 4.25,0.66 8.54,0.34 12.81,1.28 3.76,0.82 7.74,0.69 11.62,1.33 6.35,1.05 12.79,1.49 19.17,2.37 4.48,0.62 9,0.28 13.51,1.26 3.71,0.8 7.67,0.48 11.5,1.22 3.66,0.71 7.43,0.86 11.14,1.25 6.28,0.66 12.57,1.3 18.85,1.99 1.55,0.17 3.08,0.61 4.63,0.72 3.56,0.26 7.11,0.25 10.66,0.93 4.23,0.81 8.58,0.99 12.88,1.43 3.8,0.39 7.61,0.76 11.41,1.18 3.75,0.41 7.5,0.79 11.23,1.3 3.89,0.53 7.81,0.5 11.72,1.08 4.79,0.71 9.68,0.58 14.52,1.35 5.7,0.91 11.54,0.93 17.21,1.96 5.02,0.91 10.11,0.59 15.12,1.66 4.48,0.95 9.16,1.01 13.75,1.44 4.55,0.42 9.11,0.83 13.66,1.22 5.13,0.44 10.27,0.82 15.4,1.29 4,0.37 8.01,0.3 12.02,1.07 4.75,0.92 9.66,1.04 14.49,1.5 7.58,0.72 15.17,1.32 22.73,2.17 4.9,0.55 9.82,0.39 14.73,1.27 4.66,0.83 9.5,0.63 14.26,1.27 6.25,0.84 12.59,1.09 18.88,1.64 3.69,0.32 7.37,0.74 11.05,1.05 5.02,0.42 10.05,0 15.09,1.02 4.62,0.92 9.42,0.94 14.15,1.31 7.96,0.62 15.93,1.14 23.88,1.84 5.91,0.51 11.79,1.32 17.69,1.83 6.13,0.53 12.28,0.89 18.42,1.3 2.87,0.19 5.74,0.26 8.6,0.53 6.17,0.59 12.32,1.32 18.48,1.91 3.35,0.32 6.74,0.36 10.09,0.7 5.41,0.55 10.8,1.27 16.2,1.85 6.12,0.66 12.26,1.2 18.37,1.9 4.95,0.57 9.88,1.34 14.83,1.98 6.1,0.8 12.21,1.57 18.31,2.34 5.36,0.67 10.73,1.26 16.09,1.98 4.49,0.6 8.97,1.33 13.45,2.01 z`,
    flipped: true
  },
  kCzcut2: {
    viewBox: [1e3, 101],
    path: `M 1000,0.02004487 V 102.75 c -333.33,0 -666.67,0 -1000,0 0,-1.75393 0,-3.507852 0,-5.261778 1.81,-0.290651 3.61,-0.601346 5.42,-0.851907 4.7,-0.651458 9.4,-1.252804 14.1,-1.914285 4.6,-0.641436 9.2,-1.353029 13.81,-1.964397 6.17,-0.82184 12.36,-1.573523 18.54,-2.355272 3.63,-0.461032 7.25,-0.982199 10.88,-1.373074 4.88,-0.531189 9.77,-0.932086 14.65,-1.453253 6.31,-0.671503 12.6,-1.443231 18.91,-2.104711 4.62,-0.4911 9.25,-0.881975 13.87,-1.292894 4.76,-0.430965 9.53,-0.811818 14.29,-1.242782 4.55,-0.41092 9.09,-0.922064 13.65,-1.272849 6,-0.461032 12.03,-0.420943 18.01,-1.262827 4.11,-0.581301 8.26,-0.801795 12.4,-1.182648 4.59,-0.420942 9.19,-0.771727 13.77,-1.292894 5.12,-0.581301 10.3,-0.160359 15.39,-1.232759 1.89,-0.400897 3.91,-0.200449 5.85,-0.420942 2.22,-0.250561 4.58,0.461032 6.65,-0.912042 6.26,-0.360808 12.53,-0.100224 18.77,-1.042333 4.97,-0.751683 10.03,-0.791772 15.01,-1.453253 4.15,-0.561256 8.34,-0.170382 12.5,-1.122513 4.36,-0.992221 8.92,-0.340763 13.4,-1.19267 4.91,-0.922064 10,-0.891996 15.01,-1.312938 4.8,-0.400898 9.61,-0.791773 14.4,-1.302917 4,-0.430965 8.03,-0.220494 12.01,-1.222737 3.41,-0.851907 7,-0.420942 10.52,-1.132535 4.44,-0.891997 9.07,-0.831862 13.61,-1.272849 5.21,-0.511144 10.45,-0.270606 15.66,-1.242782 4.43,-0.82184 9.01,-0.230516 13.5,-1.322962 3.78,-0.922064 7.77,-0.29065 11.68,-1.15258 4.22,-0.932086 8.66,-0.891996 13,-1.262826 2.7,-0.230516 5.41,-0.320718 8.09,-0.661481 4.45,-0.571279 8.87,-1.312939 13.3,-1.964397 4.24,-0.621391 8.52,-0.340763 12.8,-1.072401 4.43,-0.761705 9.02,-0.711593 13.54,-1.292894 3.74,-0.481077 7.51,-0.721615 11.25,-1.332984 3.76,-0.611368 7.6,-0.380852 11.39,-1.15258 3.8,-0.781749 7.72,-0.942108 11.59,-1.373073 4.3,-0.481077 8.64,-0.110247 12.95,-1.062378 3.7,-0.82184 7.59,-0.400898 11.38,-1.262827 3.59,-0.82184 7.32,-1.012266 10.99,-1.463275 3.58,-0.440988 7.21,-0.260584 10.76,-1.19267 3.2,-0.841885 6.55,-0.320718 9.88,-1.002244 4.66,-0.962153 9.57,-0.270605 14.3,-1.373073 1.6,-0.37083 3.34,-0.0902 4.97,-0.360808 4.74,-0.78175 9.57,-0.952131 14.27,-2.084666 3.58,-0.871952 7.3,-0.330741 10.98,-1.23276 4,-0.982198 8.27,-0.400897 12.44,-1.212714 4.45,-0.86193 9.11,-0.501122 13.63,-1.343006 2.19,-0.41092 4.58,0.06013 6.7,-0.53119 4.29,-1.192669 8.77,-0.721615 13.07,-1.924307 3.18,-0.891997 6.6,-0.420942 9.93,-1.162602 3.39,-0.761705 7.01,-0.380853 10.46,-1.302917 1.26,-0.33074 2.66,-0.08018 3.98,-0.260583 2.75,-0.390875 5.48,-0.891997 8.22,-1.343006 3.6,-0.591324 7.22,-0.05011 10.89,-0.871952 4.01,-0.891997 8.28,-0.360808 12.43,-1.272849 3.82,-0.841885 7.82,-0.53119 11.73,-1.242782 3.9,-0.711593 7.93,-0.511145 11.87,-1.383096 3.75,-0.841885 7.65,-0.200449 11.48,-1.052356 3.05,-0.681526 6.3,-0.420942 9.45,-0.671503 0.74,-0.06013 1.43,-0.641436 2.17,-0.701571 4.11,-0.37083 8.23,-0.180403 12.35,-1.012265 4.81,-0.982199 9.82,-0.330741 14.72,-1.463276 4.16,-0.962154 8.54,-0.29065 12.84,-1.102468 4.9,-0.932086 10,-0.491099 14.99,-1.332984 4.34,-0.731637 8.81,-0.380852 13.23,-1.11249 4.28,-0.711593 8.72,-0.451009 13.09,-0.631413 0.58,-0.02004 1.16,-0.100224 1.72,-0.220494 1,-0.210471 1.98,-0.581301 2.99,-0.70157 4.43,-0.511144 8.9,-0.06013 13.35,-1.022288 4.89,-1.062379 9.99,-0.140315 15,-1.19267 4.89,-1.022289 10,-0.180404 14.99,-1.252805 2.97,-0.641435 6.13,-0.430964 9.2,-0.581301 1.72,-0.08018 3.5,0.290651 5.06,-0.831862 0.27,-0.190426 0.73,-0.180404 1.09,-0.170381 5.94,0.180404 11.84,-0.440987 17.72,-1.1525802 4.18,-0.5011217 8.4,-0.020045 12.6,-1.0323107 4.71,-1.1325352 9.63,-0.1002244 14.49,-1.15258 4.8,-1.0423332 9.86,-0.5412115 14.8,-1.3730736 5.29,-0.8919967 10.72,-1.0122659 16.09,-1.453253 3.77,-0.3106955 7.54,-0.3507852 11.3,-1.0323108 3.17,-0.5712787 6.48,-0.3307403 9.72,-0.5512339 1,-0.070157 1.97,-0.6414358 2.97,-0.7015704 4.07,-0.2405384 8.16,-0.3207179 12.23,-0.5712788 1.88,-0.1102467 3.74,-0.60134605 5.62,-0.71159283 4.03,-0.24053843 8.07,-0.35078521 12.11,-0.5211666 C 996.28,0.20044867 998.13,0.10022435 999.99,0 Z`,
    flipped: true
  },
  kCzcutwide1: {
    viewBox: [1920, 101],
    path: `m 1920,97.5 v 5.25 H 0 C 0,68.5 0,34.25 0,0 c 3.4752,0.17 6.9312,0.34 10.4064,0.5 11.04,0.51 22.1568,0.24 33.1968,1.18 6.432,0.55 13.0752,0.5 19.6224,0.52 3.5328,0 6.7776,0.62 10.1568,0.8 5.472,0.3 11.0208,0.22 16.5312,0.45 4.0704,0.17 8.0832,0.65 12.1536,0.84 4.224,0.2 8.4672,0.21 12.6912,0.33 2.88,0.08 5.7408,0.18 8.6016,0.34 9.9648,0.58 19.9296,1.13 29.8752,1.81 7.8528,0.54 15.9744,-0.31 23.6352,1.25 0.4224,0.08 0.96,0 1.44,0.01 7.5072,0.15 15.1296,-0.05 22.4832,0.58 5.3952,0.47 10.7136,0.57 16.0896,0.78 9.504,0.37 19.008,0.85 28.5312,1.21 4.7808,0.18 9.6,0.13 14.3616,0.34 3.3984,0.15 6.7392,0.77 10.0992,0.78 8.16,0.04 16.2048,0.37 24.288,1 7.6416,0.59 15.5328,0.24 23.1744,0.84 3.6288,0.28 7.2192,0.64 10.9056,0.72 5.4336,0.12 10.9824,-0.06 16.2624,0.48 7.4112,0.75 14.8608,0.51 22.2528,0.91 4.1088,0.22 8.1984,0.56 12.288,0.85 0.864,0.06 1.7472,0.14 2.6112,0.16 9.2928,0.18 18.5664,0.18 27.7824,1.03 9.6768,0.89 19.5648,0.31 29.376,1.31 8.7936,0.9 17.9904,0.48 27.0144,1.22 8.544,0.7 17.3184,0.41 25.9584,1.21 8.1984,0.77 16.6272,0.86 24.96,1.28 8.9088,0.45 17.856,0.53 26.7456,1.35 6.8352,0.64 13.8816,0.43 20.832,1.05 8.352,0.75 17.0112,0.33 25.44,1.34 4.8576,0.58 10.1376,0.16 14.9952,0.74 8.6784,1.03 17.5872,0.56 26.2848,1.69 7.6224,0.99 15.6864,0.47 23.5776,1.21 8.2368,0.78 16.8,0.26 25.1712,1.31 6.912,0.86 14.208,0.86 21.312,1.36 6.7008,0.47 13.4784,0.38 20.1216,1.2 4.1472,0.51 8.7936,0.03 12.8256,0.66 4.6464,0.72 9.2928,0.59 13.9392,0.87 1.344,0.08 2.688,0.19 4.0512,0.27 9.5616,0.63 19.1232,1.3 28.704,1.88 6.8544,0.42 13.7856,0.56 20.6016,1.11 8.16,0.66 16.3968,0.34 24.5952,1.28 7.2192,0.82 14.8608,0.69 22.3104,1.33 12.192,1.05 24.5568,1.49 36.8064,2.37 8.6016,0.62 17.28,0.28 25.9392,1.26 7.1232,0.8 14.7264,0.48 22.08,1.22 7.0272,0.71 14.2656,0.86 21.3888,1.25 12.0576,0.66 24.1344,1.3 36.192,1.99 2.976,0.17 5.9136,0.61 8.8896,0.72 6.8352,0.26 13.6512,0.25 20.4672,0.93 8.1216,0.81 16.4736,0.99 24.7296,1.43 7.296,0.39 14.6112,0.76 21.9072,1.18 7.2,0.41 14.4,0.79 21.5616,1.3 7.4688,0.53 14.9952,0.5 22.5024,1.08 9.1968,0.71 18.5856,0.58 27.8784,1.35 10.944,0.91 22.1568,0.93 33.0432,1.96 9.6384,0.91 19.4112,0.59 29.0304,1.66 8.6016,0.95 17.5872,1.01 26.4,1.44 8.736,0.42 17.4912,0.83 26.2272,1.22 9.8496,0.44 19.7184,0.82 29.568,1.29 7.68,0.37 15.3792,0.3 23.0784,1.07 9.12,0.92 18.5472,1.04 27.8208,1.5 14.5536,0.72 29.1264,1.32 43.6416,2.17 9.408,0.55 18.8544,0.39 28.2816,1.27 8.9472,0.83 18.24,0.63 27.3792,1.27 12,0.84 24.1728,1.09 36.2496,1.64 7.0848,0.32 14.1504,0.74 21.216,1.05 9.6384,0.42 19.296,0 28.9728,1.02 8.8704,0.92 18.0864,0.94 27.168,1.31 15.2832,0.62 30.5856,1.14 45.8496,1.84 11.3472,0.51 22.6368,1.32 33.9648,1.83 11.7696,0.53 23.5776,0.89 35.3664,1.3 5.5104,0.19 11.0208,0.26 16.512,0.53 11.8464,0.59 23.6544,1.32 35.4816,1.91 6.432,0.32 12.9408,0.36 19.3728,0.7 10.3872,0.55 20.736,1.27 31.104,1.85 11.7504,0.66 23.5392,1.2 35.2704,1.9 9.504,0.57 18.9696,1.34 28.4736,1.98 11.712,0.8 23.4432,1.57 35.1552,2.34 10.2912,0.67 20.6016,1.26 30.8928,1.98 8.6208,0.6 17.2224,1.33 25.824,2.01 z`,
    flipped: true
  },
  kCzcutwide2: {
    viewBox: [1920, 101],
    path: `M 1920,0.02004487 V 102.75 c -639.9936,0 -1280.0064,0 -1920,0 0,-1.75393 0,-3.507852 0,-5.261778 3.4752,-0.290651 6.9312,-0.601346 10.4064,-0.851907 9.024,-0.651458 18.048,-1.252804 27.072,-1.914285 8.832,-0.641436 17.664,-1.353029 26.5152,-1.964397 11.8464,-0.82184 23.7312,-1.573523 35.5968,-2.355272 6.9696,-0.461032 13.92,-0.982199 20.8896,-1.373074 9.3696,-0.531189 18.7584,-0.932086 28.128,-1.453253 12.1152,-0.671503 24.192,-1.443231 36.3072,-2.104711 8.8704,-0.4911 17.76,-0.881975 26.6304,-1.292894 9.1392,-0.430965 18.2976,-0.811818 27.4368,-1.242782 8.736,-0.41092 17.4528,-0.922064 26.208,-1.272849 11.52,-0.461032 23.0976,-0.420943 34.5792,-1.262827 7.8912,-0.581301 15.8592,-0.801795 23.808,-1.182648 8.8128,-0.420942 17.6448,-0.771727 26.4384,-1.292894 9.8304,-0.581301 19.776,-0.160359 29.5488,-1.232759 3.6288,-0.400897 7.5072,-0.200449 11.232,-0.420942 4.2624,-0.250561 8.7936,0.461032 12.768,-0.912042 12.0192,-0.360808 24.0576,-0.100224 36.0384,-1.042333 9.5424,-0.751683 19.2576,-0.791772 28.8192,-1.453253 7.968,-0.561256 16.0128,-0.170382 24,-1.122513 8.3712,-0.992221 17.1264,-0.340763 25.728,-1.19267 9.4272,-0.922064 19.2,-0.891996 28.8192,-1.312938 9.216,-0.400898 18.4512,-0.791773 27.648,-1.302917 7.68,-0.430965 15.4176,-0.220494 23.0592,-1.222737 6.5472,-0.851907 13.44,-0.420942 20.1984,-1.132535 8.5248,-0.891997 17.4144,-0.831862 26.1312,-1.272849 10.0032,-0.511144 20.064,-0.270606 30.0672,-1.242782 8.5056,-0.82184 17.2992,-0.230516 25.92,-1.322962 7.2576,-0.922064 14.9184,-0.29065 22.4256,-1.15258 8.1024,-0.932086 16.6272,-0.891996 24.96,-1.262826 5.184,-0.230516 10.3872,-0.320718 15.5328,-0.661481 8.544,-0.571279 17.0304,-1.312939 25.536,-1.964397 8.1408,-0.621391 16.3584,-0.340763 24.576,-1.072401 8.5056,-0.761705 17.3184,-0.711593 25.9968,-1.292894 7.1808,-0.481077 14.4192,-0.721615 21.6,-1.332984 7.2192,-0.611368 14.592,-0.380852 21.8688,-1.15258 7.296,-0.781749 14.8224,-0.942108 22.2528,-1.373073 8.256,-0.481077 16.5888,-0.110247 24.864,-1.062378 7.104,-0.82184 14.5728,-0.400898 21.8496,-1.262827 6.8928,-0.82184 14.0544,-1.012266 21.1008,-1.463275 6.8736,-0.440988 13.8432,-0.260584 20.6592,-1.19267 6.144,-0.841885 12.576,-0.320718 18.9696,-1.002244 8.9472,-0.962153 18.3744,-0.270605 27.456,-1.373073 3.072,-0.37083 6.4128,-0.0902 9.5424,-0.360808 9.1008,-0.78175 18.3744,-0.952131 27.3984,-2.084666 6.8736,-0.871952 14.016,-0.330741 21.0816,-1.23276 7.68,-0.982198 15.8784,-0.400897 23.8848,-1.212714 8.544,-0.86193 17.4912,-0.501122 26.1696,-1.343006 4.2048,-0.41092 8.7936,0.06013 12.864,-0.53119 8.2368,-1.192669 16.8384,-0.721615 25.0944,-1.924307 6.1056,-0.891997 12.672,-0.420942 19.0656,-1.162602 6.5088,-0.761705 13.4592,-0.380853 20.0832,-1.302917 2.4192,-0.33074 5.1072,-0.08018 7.6416,-0.260583 5.28,-0.390875 10.5216,-0.891997 15.7824,-1.343006 6.912,-0.591324 13.8624,-0.05011 20.9088,-0.871952 7.6992,-0.891997 15.8976,-0.360808 23.8656,-1.272849 7.3344,-0.841885 15.0144,-0.53119 22.5216,-1.242782 7.488,-0.711593 15.2256,-0.511145 22.7904,-1.383096 7.2,-0.841885 14.688,-0.200449 22.0416,-1.052356 5.856,-0.681526 12.096,-0.420942 18.144,-0.671503 1.4208,-0.06013 2.7456,-0.641436 4.1664,-0.701571 7.8912,-0.37083 15.8016,-0.180403 23.712,-1.012265 9.2352,-0.982199 18.8544,-0.330741 28.2624,-1.463276 7.9872,-0.962154 16.3968,-0.29065 24.6528,-1.102468 9.408,-0.932086 19.2,-0.491099 28.7808,-1.332984 8.3328,-0.731637 16.9152,-0.380852 25.4016,-1.11249 8.2176,-0.711593 16.7424,-0.451009 25.1328,-0.631413 1.1136,-0.02004 2.2272,-0.100224 3.3024,-0.220494 1.92,-0.210471 3.8016,-0.581301 5.7408,-0.70157 8.5056,-0.511144 17.088,-0.06013 25.632,-1.022288 9.3888,-1.062379 19.1808,-0.140315 28.8,-1.19267 9.3888,-1.022289 19.2,-0.180404 28.7808,-1.252805 5.7024,-0.641435 11.7696,-0.430964 17.664,-0.581301 3.3024,-0.08018 6.72,0.290651 9.7152,-0.831862 0.5184,-0.190426 1.4016,-0.180404 2.0928,-0.170381 11.4048,0.180404 22.7328,-0.440987 34.0224,-1.1525802 8.0256,-0.5011217 16.128,-0.020045 24.192,-1.0323107 9.0432,-1.1325352 18.4896,-0.1002244 27.8208,-1.15258 9.216,-1.0423332 18.9312,-0.5412115 28.416,-1.3730736 10.1568,-0.8919967 20.5824,-1.0122659 30.8928,-1.453253 7.2384,-0.3106955 14.4768,-0.3507852 21.696,-1.0323108 6.0864,-0.5712787 12.4416,-0.3307403 18.6624,-0.5512339 1.92,-0.070157 3.7824,-0.6414358 5.7024,-0.7015704 7.8144,-0.2405384 15.6672,-0.3207179 23.4816,-0.5712788 3.6096,-0.1102467 7.1808,-0.60134605 10.7904,-0.71159283 7.7376,-0.24053843 15.4944,-0.35078521 23.2512,-0.5211666 C 1912.8576,0.20044867 1916.4096,0.10022435 1919.9808,0 Z`,
    flipped: true
  },
  kCzlowcut1: {
    viewBox: [1e3, 54],
    path: `M 1000,51.082558 V 55.75 H 0 C 0,37.163209 0,18.586791 0,0 c 0.94,0.1452093 1.87,0.39413953 2.81,0.41488372 5.44,0.16595349 10.87,-0.47711628 16.32,0.3007907 2.49,0.35265118 5.07,0.0414884 7.61,0.0311163 2.04,0 4.19,-0.42525582 6.09,0.10372093 2.25,0.62232555 4.44,0.44599995 6.66,0.50823255 2.45,0.072605 4.98,-0.2385582 7.34,0.2800465 2.14,0.4667442 4.18,0.3733953 6.29,0.2593023 0.54,-0.031116 1.08,-0.062233 1.62,-0.041488 4.94,0.2385581 9.87,0.5808372 14.81,0.7156744 4.3,0.114093 8.54,1.1513023 12.87,0.7260465 1.65,-0.1659535 3.33,0.010372 4.99,0.062232 3.15,0.103721 6.3,0.2281861 9.45,0.331907 1.83,0.062233 3.72,-0.1763256 5.47,0.2489302 2.37,0.5808373 4.7,0.3630233 7.06,0.3733954 3.12,0 6.24,0 9.36,0.093349 2.41,0.072605 4.81,0.217814 7.21,0.446 3.06,0.2904186 6.2,-0.9231162 9.2,0.5600931 0.2,0.1037209 0.49,0.010372 0.74,0 3.25,-0.051861 6.5,-0.1970698 9.74,-0.1244652 2.15,0.051861 4.3,0.5289768 6.45,0.6119535 2.87,0.103721 5.75,-0.062233 8.62,0.031116 1.93,0.062233 3.86,0.4771163 5.79,0.5289768 3.79,0.093349 7.64,-0.3733954 11.36,0.1555813 5.83,0.8193954 11.67,-0.072605 17.53,0.8090233 5.42,0.8090233 11.02,-0.1037209 16.55,0.4771163 4.72,0.4978604 9.5,-0.051861 14.28,0.5704651 4.72,0.6119535 9.52,-0.062233 14.3,0.5289767 4.35,0.5393489 8.76,0 13.18,0.6534419 4.77,0.7053027 9.67,-0.114093 14.52,0.6534417 2.98,0.466745 6.07,0.134838 9.1,0.290419 6.17,0.321535 12.34,0.757163 18.52,1.08907 2.16,0.114093 4.33,0 6.49,0.134837 5.76,0.363023 11.51,0.819395 17.26,1.213535 1.74,0.124465 3.49,0.134837 5.24,0.269674 1.44,0.114093 2.87,0.414884 4.31,0.466745 2.29,0.08298 4.58,0.03112 6.87,0.05186 0.5,0 0.99,0.06223 1.49,0.124465 1.39,0.176326 2.8,0.622326 4.17,0.508233 3.43,-0.290419 6.78,0 10.18,0.549721 3.51,0.560093 7.12,0.477116 10.67,0.892 3.45,0.404511 6.91,-0.09335 10.38,0.663814 3.18,0.69493 6.53,0.601581 9.8,0.798651 6.02,0.363023 12.04,0.663814 18.06,1.047581 1.36,0.08298 2.69,0.456372 4.05,0.528977 3.77,0.217814 7.55,0.321535 11.32,0.528977 4.19,0.228186 8.37,0.560093 12.55,0.757162 3.8,0.176326 7.61,0.134838 11.39,0.819396 2.93,0.528976 5.93,0.653442 8.91,0.871256 3.64,0.269674 7.29,0.49786 10.94,0.643069 6.23,0.259303 12.46,0.383768 18.69,0.674186 2.06,0.09335 4.1,0.653442 6.16,0.777907 5.94,0.352652 11.88,0.549721 17.82,0.881628 2.11,0.114093 4.21,0.487489 6.32,0.632698 1.87,0.124465 3.75,0.05186 5.62,0.165953 1.19,0.0726 2.36,0.446 3.54,0.497861 5.28,0.238558 10.55,0.414884 15.83,0.622325 1.75,0.0726 3.49,0.124466 5.24,0.238559 6,0.404511 11.99,0.850511 17.99,1.234279 1.87,0.114093 3.75,0 5.62,0.124465 5.02,0.331907 10.02,0.850511 15.04,1.08907 4.97,0.238558 9.95,-0.186698 14.91,0.705302 2.07,0.373395 4.24,0.145209 6.36,0.300791 5.19,0.373395 10.37,0.840139 15.55,1.223907 3.51,0.259302 7.03,0.477116 10.55,0.643069 4.78,0.228186 9.56,0.383768 14.33,0.59121 3.61,0.155581 7.23,0.311162 10.84,0.539348 5.97,0.373396 11.95,0.08298 17.95,0.622326 7.34,0.663814 14.74,0.508233 22.11,1.338 5.15,0.580837 10.39,0.456372 15.58,0.622326 2.7,0.09335 5.4,0.124465 8.1,0.217814 2.58,0.08298 5.15,0.207441 7.73,0.331907 3.15,0.145209 6.31,0.30079 9.46,0.466744 4.85,0.259302 9.71,0.560093 14.56,0.767535 6.44,0.280046 12.88,0.466744 19.32,0.726046 3.24,0.134837 6.48,0.363023 9.72,0.497861 5.64,0.238558 11.27,-0.528977 16.94,0.269674 4.39,0.622326 8.88,0.446 13.33,0.632698 5.06,0.207442 10.11,-0.228186 15.18,0.487488 3.61,0.518605 7.32,0.155581 10.98,0.331907 5.43,0.259302 10.85,0.871256 16.28,0.933488 10.24,0.103721 20.46,0.311163 30.67,1.03721 5.8,0.414883 11.64,0.352651 17.46,0.560093 2.99,0.103721 5.98,0.342279 8.97,0.49786 6.35,0.352651 12.7,0.69493 19.06,1.026837 1.08,0.06223 2.17,0.02074 3.25,0.103721 5.23,0.404512 10.45,0.871256 15.68,1.265396 4.9,0.363023 9.8,0.653442 14.7,0.974976 0.33,0.02075 0.66,0.07261 0.99,0.103721 4.35,0.404512 8.69,0.819396 13.04,1.213535 5.18,0.466744 10.36,0.892 15.54,1.358744 4.35,0.39414 8.7,0.819396 13.06,1.23428 z`,
    flipped: true
  },
  kCzlowcut2: {
    viewBox: [1e3, 54],
    path: `m 999.98,0 v 55.75 c -333.32333,0 -666.65667,0 -999.98,0 0,-1.5 0,-3 0,-4.5 4.3899122,-0.42 8.7698246,-0.86 13.159737,-1.26 6.209876,-0.56 12.409752,-1.1 18.619627,-1.62 7.169857,-0.59 14.339714,-1.18 21.51957,-1.7 4.269915,-0.31 8.549829,-0.51 12.819744,-0.76 1.449971,-0.08 2.909941,-0.12 4.359912,-0.23 5.639888,-0.41 11.269775,-0.87 16.909662,-1.25 3.229936,-0.22 6.459871,-0.35 9.699806,-0.48 4.309912,-0.18 8.629832,-0.32 12.939742,-0.51 5.0199,-0.21 10.0398,-0.51 15.0697,-0.67 6.43987,-0.21 12.88974,-0.34 19.32961,-0.5 7.08986,-0.18 14.16972,-0.37 21.25958,-0.55 0.20999,0 0.41999,0 0.61998,-0.04 5.2599,-1.19 10.62979,-0.19 15.96968,-1 5.0899,-0.77 10.3598,-0.38 15.54969,-0.49 2.65995,-0.06 5.3299,-0.04 7.98984,-0.16 1.74997,-0.08 3.48993,-0.45 5.2499,-0.52 6.51987,-0.27 13.03974,0.54 19.57961,-0.2 4.23991,-0.48 8.54983,-0.4 12.81974,-0.6 4.59991,-0.21 9.20982,-0.46 13.80972,-0.67 4.30992,-0.2 8.61983,-0.4 12.92975,-0.57 5.56988,-0.22 11.12977,-0.41 16.69966,-0.62 4.80991,-0.18 9.61981,-0.35 14.43971,-0.54 3.69993,-0.14 7.37986,-0.25 11.07978,-0.59 7.76985,-0.71 15.59969,-0.89 23.39953,-1.23 2.73995,-0.12 5.49989,-0.06 8.23984,-0.1 1.86996,-0.03 3.73992,-0.06 5.60989,-0.15 2.14995,-0.1 4.29991,-0.3 6.44987,-0.39 2.19995,-0.09 4.41991,-0.04 6.61987,-0.17 4.9599,-0.3 9.8998,-0.75 14.8597,-1.02 6.34987,-0.34 12.71974,-0.46 19.06962,-0.85 4.7099,-0.29 9.38981,-1.01 14.08971,-1.26 6.10988,-0.32 12.22976,-0.36 18.33964,-0.53 1.65996,-0.05 3.32993,-0.07 4.9899,-0.21 4.7399,-0.39 9.47981,-0.89 14.21971,-1.23 3.96992,-0.28 7.95984,-0.39 11.93976,-0.6 4.55991,-0.24 9.12982,-0.51 13.68973,-0.75 3.83992,-0.2 7.67985,0.31 11.53977,-0.5 3.68993,-0.78 7.50985,0.05 11.29977,-0.67 3.71993,-0.71 7.59985,-0.57 11.40978,-0.88 3.07993,-0.25 6.13987,-0.06 9.24981,-0.54 4.8199,-0.74 9.76981,-0.68 14.65971,-0.89 6.33987,-0.27 12.68974,-0.47 19.03962,-0.7 0.28999,-0.01 0.59999,0 0.86998,-0.09 3.32993,-1.19 6.85986,-0.38 10.30979,-1.16 3.50993,-0.8 7.29986,-0.25 10.98978,-0.75 4.23992,-0.57 8.56983,-0.02 12.86975,-0.65 4.16991,-0.61 8.42983,0.08 12.65974,-0.62 3.45993,-0.57 7.03986,-0.35 10.55979,-0.59 3.26994,-0.22 6.51987,-0.63 9.78981,-0.87 4.31991,-0.32 8.64982,-0.59 12.96974,-0.84 1.28997,-0.07 2.58995,0.04 3.86992,-0.04 0.77998,-0.04 1.53997,-0.29 2.30995,-0.43 0.51999,-0.1 1.02998,-0.24 1.55997,-0.27 3.27994,-0.18 6.54987,-0.33 9.82981,-0.49 2.64994,-0.13 5.29989,-0.3 7.94984,-0.4 1.54997,-0.06 3.17993,0.77 4.5999,-0.53 0.1,-0.09 0.32,-0.05 0.48999,-0.04 4.43992,0.11 8.84983,0.13 13.27974,-0.55 3.46993,-0.53 7.04986,-0.32 10.55979,-0.61 3.75992,-0.31 7.52985,0.02 11.31977,-0.72 4.12992,-0.8 8.39983,0.12 12.64975,-0.61 3.79992,-0.65 7.75984,0.17 11.66977,-0.55 4.16991,-0.76 8.43983,0 12.69974,-0.71 4.62991,-0.78 9.38981,0.2 14.14972,-0.66 4.39991,-0.79 8.99982,0.24 13.50973,-0.56 1.93996,-0.35 3.98992,0 5.98988,-0.06 4.19991,-0.15 8.39983,-0.38 12.60975,-0.54 4.37991,-0.17 8.75982,-0.34 13.14973,-0.44 4.72991,-0.11 9.45981,0.11 14.18972,-0.55 4.42991,-0.62 8.91982,0.27 13.42973,-0.33 3.80992,-0.51 7.73985,-0.06 11.60977,-0.15 1.14998,-0.03 2.29995,-0.62 3.44993,-0.63 3.74992,-0.03 7.49985,0.08 11.23977,0.14 0.53999,0 1.07998,0 1.61997,-0.06 1.80997,-0.19 3.60993,-0.54 5.42989,-0.58 2.82995,-0.06 5.65989,0.09 8.49983,0.13 0.44999,0 1.02998,0.09 1.33998,-0.15 1.24997,-0.93 2.61994,-0.48 3.95992,-0.5 0.78998,0 1.57997,0.1 2.36995,0.06 3.29993,-0.18 6.59987,0.28 9.9298,-0.37 2.48995,-0.49 5.1499,-0.21 7.72985,-0.05 3.75992,0.23 7.42985,-0.43 11.14977,-0.68 4.08992,-0.27 8.16984,0.53 12.29976,-0.25 4.49991,-0.84 9.09982,0.23 13.71972,-0.61 4.28992,-0.79 8.76983,-0.04 13.17974,-0.64 3.29993,-0.45 6.71987,0 10.0798,-0.07 1.39997,-0.03 2.79994,-0.48 4.19991,-0.52 3.65993,-0.11 7.35986,0.19 10.97978,-0.23 2.12996,-0.25 4.25992,-0.55 6.37988,-0.44 6.54987,0.33 13.06974,-0.59 19.6196,-0.45 2.61995,0.06 5.2399,-0.06 7.85985,-0.04 0.94998,0 1.28997,-0.28 1.07998,-1.25 -0.07,-0.3 0.18999,-0.68 0.29999,-1.02 z`,
    flipped: true
  },
  kCzlowcutwide1: {
    viewBox: [1920, 54],
    path: `M 1920,51.082558 V 55.75 H 0 C 0,37.163209 0,18.586791 0,0 1.8048,0.1452093 3.5904,0.39413953 5.3952,0.41488372 15.84,0.58083721 26.2656,-0.06223256 36.7296,0.71567442 c 4.7808,0.35265118 9.7344,0.0414884 14.6112,0.0311163 3.9168,0 8.0448,-0.42525582 11.6928,0.10372093 4.32,0.62232555 8.5248,0.44599995 12.7872,0.50823255 4.704,0.072605 9.5616,-0.2385582 14.0928,0.2800465 4.1088,0.4667442 8.0256,0.3733953 12.0768,0.2593023 1.0368,-0.031116 2.0736,-0.062233 3.1104,-0.041488 9.4848,0.2385581 18.9504,0.5808372 28.4352,0.7156744 8.256,0.114093 16.3968,1.1513023 24.7104,0.7260465 3.168,-0.1659535 6.3936,0.010372 9.5808,0.062232 6.048,0.103721 12.096,0.2281861 18.144,0.331907 3.5136,0.062233 7.1424,-0.1763256 10.5024,0.2489302 4.5504,0.5808373 9.024,0.3630233 13.5552,0.3733954 5.9904,0 11.9808,0 17.9712,0.093349 4.6272,0.072605 9.2352,0.217814 13.8432,0.446 5.8752,0.2904186 11.904,-0.9231162 17.664,0.5600931 0.384,0.1037209 0.9408,0.010372 1.4208,0 6.24,-0.051861 12.48,-0.1970698 18.7008,-0.1244652 4.128,0.051861 8.256,0.5289768 12.384,0.6119535 5.5104,0.103721 11.04,-0.062233 16.5504,0.031116 3.7056,0.062233 7.4112,0.4771163 11.1168,0.5289768 7.2768,0.093349 14.6688,-0.3733954 21.8112,0.1555813 11.1936,0.8193954 22.4064,-0.072605 33.6576,0.8090233 10.4064,0.8090233 21.1584,-0.1037209 31.776,0.4771163 9.0624,0.4978604 18.24,-0.051861 27.4176,0.5704651 9.0624,0.6119535 18.2784,-0.062233 27.456,0.5289767 8.352,0.5393489 16.8192,0 25.3056,0.6534419 9.1584,0.7053027 18.5664,-0.114093 27.8784,0.6534417 5.7216,0.466745 11.6544,0.134838 17.472,0.290419 11.8464,0.321535 23.6928,0.757163 35.5584,1.08907 4.1472,0.114093 8.3136,0 12.4608,0.134837 11.0592,0.363023 22.0992,0.819395 33.1392,1.213535 3.3408,0.124465 6.7008,0.134837 10.0608,0.269674 2.7648,0.114093 5.5104,0.414884 8.2752,0.466745 4.3968,0.08298 8.7936,0.03112 13.1904,0.05186 0.96,0 1.9008,0.06223 2.8608,0.124465 2.6688,0.176326 5.376,0.622326 8.0064,0.508233 6.5856,-0.290419 13.0176,0 19.5456,0.549721 6.7392,0.560093 13.6704,0.477116 20.4864,0.892 6.624,0.404511 13.2672,-0.09335 19.9296,0.663814 6.1056,0.69493 12.5376,0.601581 18.816,0.798651 11.5584,0.363023 23.1168,0.663814 34.6752,1.047581 2.6112,0.08298 5.1648,0.456372 7.776,0.528977 7.2384,0.217814 14.496,0.321535 21.7344,0.528977 8.0448,0.228186 16.0704,0.560093 24.096,0.757162 7.296,0.176326 14.6112,0.134838 21.8688,0.819396 5.6256,0.528976 11.3856,0.653442 17.1072,0.871256 6.9888,0.269674 13.9968,0.49786 21.0048,0.643069 11.9616,0.259303 23.9232,0.383768 35.8848,0.674186 3.9552,0.09335 7.872,0.653442 11.8272,0.777907 11.4048,0.352652 22.8096,0.549721 34.2144,0.881628 4.0512,0.114093 8.0832,0.487489 12.1344,0.632698 3.5904,0.124465 7.2,0.05186 10.7904,0.165953 2.2848,0.0726 4.5312,0.446 6.7968,0.497861 10.1376,0.238558 20.256,0.414884 30.3936,0.622325 3.36,0.0726 6.7008,0.124466 10.0608,0.238559 11.52,0.404511 23.0208,0.850511 34.5408,1.234279 3.5904,0.114093 7.2,0 10.7904,0.124465 9.6384,0.331907 19.2384,0.850511 28.8768,1.08907 9.5424,0.238558 19.104,-0.186698 28.6272,0.705302 3.9744,0.373395 8.1408,0.145209 12.2112,0.300791 9.9648,0.373395 19.9104,0.840139 29.856,1.223907 6.7392,0.259302 13.4976,0.477116 20.256,0.643069 9.1776,0.228186 18.3552,0.383768 27.5136,0.59121 6.9312,0.155581 13.8816,0.311162 20.8128,0.539348 11.4624,0.373396 22.944,0.08298 34.464,0.622326 14.0928,0.663814 28.3008,0.508233 42.4512,1.338 9.888,0.580837 19.9488,0.456372 29.9136,0.622326 5.184,0.09335 10.368,0.124465 15.552,0.217814 4.9536,0.08298 9.888,0.207441 14.8416,0.331907 6.048,0.145209 12.1152,0.30079 18.1632,0.466744 9.312,0.259302 18.6432,0.560093 27.9552,0.767535 12.3648,0.280046 24.7296,0.466744 37.0944,0.726046 6.2208,0.134837 12.4416,0.363023 18.6624,0.497861 10.8288,0.238558 21.6384,-0.528977 32.5248,0.269674 8.4288,0.622326 17.0496,0.446 25.5936,0.632698 9.7152,0.207442 19.4112,-0.228186 29.1456,0.487488 6.9312,0.518605 14.0544,0.155581 21.0816,0.331907 10.4256,0.259302 20.832,0.871256 31.2576,0.933488 19.6608,0.103721 39.2832,0.311163 58.8864,1.03721 11.136,0.414883 22.3488,0.352651 33.5232,0.560093 5.7408,0.103721 11.4816,0.342279 17.2224,0.49786 12.192,0.352651 24.384,0.69493 36.5952,1.026837 2.0736,0.06223 4.1664,0.02074 6.24,0.103721 10.0416,0.404512 20.064,0.871256 30.1056,1.265396 9.408,0.363023 18.816,0.653442 28.224,0.974976 0.6336,0.02075 1.2672,0.07261 1.9008,0.103721 8.352,0.404512 16.6848,0.819396 25.0368,1.213535 9.9456,0.466744 19.8912,0.892 29.8368,1.358744 8.352,0.39414 16.704,0.819396 25.0752,1.23428 z`,
    flipped: true
  },
  kCzlowcutwide2: {
    viewBox: [1920, 54],
    path: `m 1919.9616,0 v 55.75 c -639.9808,0 -1279.9808,0 -1919.9616,0 0,-1.5 0,-3 0,-4.5 8.4286314,-0.42 16.838063,-0.86 25.266695,-1.26 11.922961,-0.56 23.826723,-1.1 35.749685,-1.62 13.766124,-0.59 27.532249,-1.18 41.31757,-1.7 8.19824,-0.31 16.41568,-0.51 24.61391,-0.76 2.78395,-0.08 5.58709,-0.12 8.37103,-0.23 10.82859,-0.41 21.63797,-0.87 32.46655,-1.25 6.20148,-0.22 12.40296,-0.35 18.62363,-0.48 8.27504,-0.18 16.56927,-0.32 24.8443,-0.51 9.63821,-0.21 19.27642,-0.51 28.93383,-0.67 12.36455,-0.21 24.7483,-0.34 37.11285,-0.5 13.61253,-0.18 27.20586,-0.37 40.81839,-0.55 0.40319,0 0.80638,0 1.19037,-0.04 10.099,-1.19 20.4092,-0.19 30.66179,-1 9.77261,-0.77 19.8908,-0.38 29.8554,-0.49 5.1071,-0.06 10.2334,-0.04 15.3405,-0.16 3.35993,-0.08 6.70066,-0.45 10.0798,-0.52 12.51814,-0.27 25.03629,0.54 37.59284,-0.2 8.14064,-0.48 16.41567,-0.4 24.61391,-0.6 8.83182,-0.21 17.68285,-0.46 26.51467,-0.67 8.27504,-0.2 16.55007,-0.4 24.8251,-0.57 10.69419,-0.22 21.36918,-0.41 32.06336,-0.62 9.23502,-0.18 18.47003,-0.35 27.72425,-0.54 7.10386,-0.14 14.16932,-0.25 21.27317,-0.59 14.9181,-0.71 29.9514,-0.89 44.9271,-1.23 5.2607,-0.12 10.55979,-0.06 15.82049,-0.1 3.59033,-0.03 7.18065,-0.06 10.77098,-0.15 4.12792,-0.1 8.25584,-0.3 12.38375,-0.39 4.22392,-0.09 8.48624,-0.04 12.71015,-0.17 9.52301,-0.3 19.00762,-0.75 28.53063,-1.02 12.19176,-0.34 24.42191,-0.46 36.61367,-0.85 9.04302,-0.29 18.02844,-1.01 27.05226,-1.26 11.73096,-0.32 23.48113,-0.36 35.21209,-0.53 3.18714,-0.05 6.39347,-0.07 9.58061,-0.21 9.10062,-0.39 18.20124,-0.89 27.30185,-1.23 7.62225,-0.28 15.2829,-0.39 22.92435,-0.6 8.75502,-0.24 17.52925,-0.51 26.28427,-0.75 7.37265,-0.2 14.74531,0.31 22.15636,-0.5 7.08466,-0.78 14.41891,0.05 21.69556,-0.67 7.14226,-0.71 14.59171,-0.57 21.90677,-0.88 5.91348,-0.25 11.78856,-0.06 17.75964,-0.54 9.25417,-0.74 18.75807,-0.68 28.14667,-0.89 12.1725,-0.27 24.3643,-0.47 36.556,-0.7 0.5568,-0.01 1.152,0 1.6704,-0.09 6.3935,-1.19 13.1709,-0.38 19.7948,-1.16 6.7391,-0.8 14.0157,-0.25 21.1004,-0.75 8.1406,-0.57 16.4541,-0.02 24.7099,-0.65 8.0062,-0.61 16.1853,0.08 24.3067,-0.62 6.6431,-0.57 13.5165,-0.35 20.2748,-0.59 6.2783,-0.22 12.5181,-0.63 18.7964,-0.87 8.2943,-0.32 16.6077,-0.59 24.9019,-0.84 2.4768,-0.07 4.9727,0.04 7.4303,-0.04 1.4975,-0.04 2.9567,-0.29 4.4351,-0.43 0.9984,-0.1 1.9775,-0.24 2.9951,-0.27 6.2975,-0.18 12.5758,-0.33 18.8733,-0.49 5.0878,-0.13 10.1757,-0.3 15.2636,-0.4 2.976,-0.06 6.1055,0.77 8.8319,-0.53 0.192,-0.09 0.6144,-0.05 0.9407,-0.04 8.5247,0.11 16.9917,0.13 25.4971,-0.55 6.6623,-0.53 13.5358,-0.32 20.2748,-0.61 7.2191,-0.31 14.4573,0.02 21.734,-0.72 7.9294,-0.8 16.1277,0.12 24.2875,-0.61 7.2959,-0.65 14.8989,0.17 22.406,-0.55 8.0062,-0.76 16.2044,0 24.3835,-0.71 8.8894,-0.78 18.0284,0.2 27.1674,-0.66 8.4479,-0.79 17.2797,0.24 25.9387,-0.56 3.7247,-0.35 7.6607,0 11.5006,-0.06 8.0638,-0.15 16.1277,-0.38 24.2107,-0.54 8.4094,-0.17 16.8189,-0.34 25.2475,-0.44 9.0814,-0.11 18.1628,0.11 27.2443,-0.55 8.5054,-0.62 17.126,0.27 25.785,-0.33 7.3151,-0.51 14.8605,-0.06 22.2908,-0.15 2.2079,-0.03 4.4159,-0.62 6.6239,-0.63 7.1998,-0.03 14.3997,0.08 21.5803,0.14 1.0368,0 2.0736,0 3.1104,-0.06 3.4751,-0.19 6.931,-0.54 10.4254,-0.58 5.4334,-0.06 10.8669,0.09 16.3196,0.13 0.864,0 1.9776,0.09 2.5728,-0.15 2.3999,-0.93 5.0303,-0.48 7.603,-0.5 1.5168,0 3.0336,0.1 4.5503,0.06 6.3359,-0.18 12.6718,0.28 19.0653,-0.37 4.7807,-0.49 9.8878,-0.21 14.8413,-0.05 7.219,0.23 14.2653,-0.43 21.4075,-0.68 7.8527,-0.27 15.6861,0.53 23.6156,-0.25 8.6398,-0.84 17.4716,0.23 26.3418,-0.61 8.2367,-0.79 16.8381,-0.04 25.3051,-0.64 6.3359,-0.45 12.9022,0 19.3532,-0.07 2.688,-0.03 5.3759,-0.48 8.0639,-0.52 7.027,-0.11 14.1309,0.19 21.0812,-0.23 4.0895,-0.25 8.179,-0.55 12.2493,-0.44 12.5758,0.33 25.0939,-0.59 37.6697,-0.45 5.0303,0.06 10.0606,-0.06 15.0909,-0.04 1.8239,0 2.4767,-0.28 2.0735,-1.25 -0.1344,-0.3 0.3648,-0.68 0.576,-1.02 z`,
    flipped: true
  },
  kCzjag: {
    viewBox: [1e3, 99],
    path: `m0,58V0h1000v67H427c0,1.5-.02,2.87.02,4.24,0,.27.22.53.35.8.21.43.6.84.61,1.27.05,3.21.02,6.42.04,9.62,0,.36.11.95.32,1.03.82.31.66.95.66,1.54,0,4.46,0,8.92,0,13.38,0,.36-.04.72-.06,1.08h-3.86c-.05-.33-.09-.64-.11-.78-1-.2-1.94-.21-2.72-.57-1.63-.74-3.05-2.02-5.05-1.62-.35.07-.73.01-1.09.01-.08-.41-.14-.71-.2-.97-.83-.05-1.68.13-2.3-.17-1.64-.82-3.06-2.15-5.09-1.9-.1.01-.3-.09-.31-.17-.22-1.18-1.14-.68-1.82-.82-.6-.12-1.15-.41-1.73-.63.03-.1.06-.2.08-.3-.98-.39-2.48.77-2.93-1.04-.64,0-1.22.02-1.8,0-.28-.01-.77-.07-.8-.19-.27-1.26-1.24-.69-1.95-.81-.39-.06-1.09-.13-1.11-.28-.15-1.09-.94-.64-1.51-.72-.52-.07-1.44-.1-1.47-.28-.19-1.08-.95-.65-1.53-.72-.49-.06-1.35-.02-1.39-.2-.33-1.25-1.28-.65-1.97-.82-.52-.13-1.01-.42-1.51-.63l.1-.31q-2.64-.15-2.9-.66c-1.28-.44-2.22-.86-3.22-1.1-1.35-.32-2.31-1.72-3.93-1.33-.29.07-.73-.51-1.1-.79-.9-.49-2.37.59-2.86-1.02-1-.59-2.55.72-3.01-1.09-1.03-.4-2.51.72-2.98-.9-1-.64-2.57.74-3.01-1.09-1.03-.43-2.53.74-3.01-1.02-1.03-.39-2.52.73-3-1-1.05-.37-2.52.69-2.93-.69-1.22-.42-2.22-.81-3.24-1.11-1.32-.38-2.32-1.69-3.93-1.31-.25.06-.64-.52-.97-.8-.88-.56-2.4.69-2.9-1.07-.97-.5-2.5.76-3-1-.97-.49-2.5.76-3-1-.97-.49-2.49.76-3-1-.96-.5-2.49.76-3-1-.96-.5-2.49.76-3.01-1.03-1.02-.41-2.57.78-3.01-.94-1.09-.48-2.6.73-2.93-.74-1.23-.43-2.19-.84-3.18-1.09-1.34-.34-2.3-1.66-3.92-1.33-.57.11-1.28-.34-1.88-.62-.86-.4-1.67-1.22-2.52-1.25-1.59-.06-3.1-.17-4.41-1.1-1.07-.77-2.19-1.12-3.5-1.05-.21.01-.45-.56-.69-.87-.92-.46-2.45.8-2.94-.97-.98-.49-2.51.76-3-1-.98-.49-2.51.76-3-1-.97-.5-2.5.76-3.01-1.04-1.03-.38-2.57.76-2.94-.68-1.24-.43-2.23-.72-3.18-1.12-.83-.35-1.59-1.08-2.43-1.19-1.41-.18-2.77-.06-4.08-.99-1.02-.72-2.26-1.45-3.7-1.11-.09.02-.3-.09-.31-.17-.22-1.17-1.14-.68-1.82-.81-.6-.12-1.15-.42-1.73-.64.03-.1.06-.2.08-.3-.98-.4-2.48.78-2.9-.94-1.04-.47-2.51.72-2.96-1.04-1.06-.4-2.6.76-3.02-.87-.99-.21-1.89-.23-2.63-.59-1.62-.79-3.07-1.98-5.05-1.6-.35.07-.73,0-1.24,0,.45-1.28-.4-.98-1-1.01-.83-.05-1.91.42-2.07-1.05-.76,0-1.57.22-2.15-.04-1.69-.77-3.12-2.2-5.21-1.94-.1.01-.3-.09-.31-.17-.26-1.25-1.25-.63-1.95-.81-.51-.13-.99-.41-1.48-.62-.87-.79-2.4.48-2.9-1.25-1.01-.54-2.61.79-3.03-1.02-1.1-.43-2.6.74-3-1-1.09-.43-2.6.74-3.02-1.09q-2.55,0-3.02-.91c-1-.46-2.48.75-2.9-.99-1.01-.51-2.55.75-2.95-.72-1.25-.43-2.3-.78-3.34-1.15-1.47-.52-2.72-1.89-4.6-1.02v1.13c0,10.33,0,20.67,0,31,0,1.53-1.14,2.67-2.68,2.67-14.71,0-29.42,0-44.12.02-.82,0-1.32-.13-1.3-1.03-.27,0-.44,0-.6,0-25.33,0-50.67,0-76,.01-.77,0-1.49.05-1.42-1.04H18.08c-.06-.33-.11-.62-.17-.97H0Z`
  },
  kCzjagwide: {
    viewBox: [1920, 99],
    path: `m0,58V0h1920v67H887c0,1.85-.01,3.59.02,5.33,0,.23.16.6.33.66.7.28.66.82.66,1.41-.01,2.87-.02,5.75.01,8.62,0,.35.23.69.38,1.03.19.43.57.86.57,1.29.05,3.58.03,7.17.03,10.75v3.87h-2.87c-.09-.34-.18-.67-.27-.99-1.58-.01-3.01.12-4.47-.78-.91-.56-1.85-1.64-3.29-1.23-.78.22-1.51-.26-2.28-.58-1.25-.52-2.26-1.78-3.88-1.43-.35.07-.82-.48-1.24-.74-.89-.55-2.37.55-2.84-1.05-1-.64-2.56.73-2.99-1.02-1-.61-2.57.77-2.99-1.06-1.04-.47-2.56.77-2.99-.93-1.01-.62-2.58.76-3-1.06-1.03-.49-2.57.79-3-.99-1.02-.51-2.57.79-3-.99-1.05-.47-2.56.68-3.04-1.05-1.04-.37-2.51.69-2.93-.69-1.22-.42-2.22-.8-3.24-1.1-1.32-.38-2.32-1.68-3.93-1.31-.25.06-.64-.52-.97-.8-.88-.57-2.41.69-2.9-1.07-.97-.49-2.5.76-3-1-.97-.49-2.49.76-3-1-.96-.5-2.49.76-3.01-1.04q-2.69-.16-2.99-.99c-1.02-.41-2.58.79-3.03-.98-1.09-.41-2.59.75-2.92-.7-1.24-.43-2.18-.86-3.17-1.09-1.35-.32-2.31-1.72-3.93-1.33-.29.07-.73-.51-1.1-.79-.86-.61-2.41.7-2.84-1.01-1.01-.62-2.58.75-3-1.08-1.04-.42-2.53.72-3.03-1.01-1.01-.41-2.51.73-2.98-.92-1-.61-2.57.77-2.99-1.06-1.04-.47-2.56.77-3.01-1-1.02-.48-2.55.79-2.99-1-1.03-.48-2.56.8-2.92-.69-1.28-.45-2.31-.85-3.37-1.17-1.28-.39-2.27-1.64-3.82-1.24-.19.05-.67-.22-.68-.37-.06-.81-.61-.6-1.08-.61-.62,0-1.24,0-1.92,0-.05-.37-.1-.67-.14-1-.38,0-.66,0-.95,0-1.19.02-2.27-.04-3.41-.69-1.15-.67-2.29-1.74-3.9-1.36-.24.06-.64-.54-1.15-1.01-.72-.3-2.22.86-2.68-.8-1-.61-2.57.77-2.99-1.06-1.04-.47-2.56.77-3.01-1.01-1.02-.47-2.55.79-2.92-.69-1.27-.45-2.32-.8-3.36-1.19-1.03-.38-2.04-.81-3.07-1.2-.62-.24-1.24-.45-1.86-.67.03-.12.06-.24.09-.35-1.45-.04-2.85.19-4.27-.74-1.05-.69-2.22-1.69-3.79-1.29-.23.06-.64-.54-1.17-1.02-.69-.31-2.21.94-2.66-.84-1.02-.48-2.56.79-2.98-.92-1.02-.64-2.59.76-3-1.01-1.02-.62-2.59.76-2.94-.77-1.28-.45-2.39-.69-3.35-1.21-1.61-.86-3.22-1.47-5.07-1.19-.12.02-.24-.02-.39-.04-.09-.32-.18-.65-.23-.81-1.12-.51-2.62.65-3-.79-1.23-.42-2.23-.8-3.25-1.1-1.32-.39-2.32-1.69-3.93-1.31-.24.06-.64-.53-1.24-1.06-.61-.3-2.15.98-2.6-.8-1.01-.5-2.55.78-3-1-1-.5-2.54.78-3-1.01-1-.49-2.53.77-3-1-1-.49-2.53.77-3-1-.99-.49-2.52.77-3.01-1.02-1.01-.41-2.52.74-2.99-.97-1.02-.51-2.56.8-2.92-.7-1.28-.45-2.33-.81-3.37-1.18-1.46-.53-2.74-1.85-4.58-1.01v1.16c0,10.29,0,20.58,0,30.87,0,1.65-1.09,2.77-2.7,2.77-15.67,0-31.33,0-47,0-.77,0-1.49.05-1.42-1-.18-.01-.27-.02-.35-.02-105.25,0-210.49,0-315.74,0-.58,0-1.18.08-1.75-.02-.44-.08-.85-.38-1.27-.58.03-.13.07-.27.1-.4H65.09c-.06-.35-.11-.65-.16-.99H0Z`
  },
  kCzburst1: {
    viewBox: [1e3, 106],
    path: `m1000,14.25h-122.2c.03.2.01.37.08.49,3.06,5.12,6.15,10.22,9.19,15.34,3.17,5.34,6.29,10.71,9.44,16.05,4.07,6.9,8.16,13.8,12.23,20.7.58.98,1.22,1.95,1.64,2.99.44,1.09-.02,2.07-.95,2.52-.85.41-2.37-.02-2.97-.7-.56-.65-1.26-1.18-1.91-1.75-5.25-4.53-10.51-9.06-15.76-13.58-4.89-4.22-9.79-8.43-14.68-12.65-.09-.08-.18-.18-.27-.26-.36-.3-.73-.6-1.1-.9-.25.49-.59.95-.72,1.46-.47,1.8-.81,3.63-1.29,5.43-.95,3.58-1.95,7.14-2.94,10.7-1.93,6.97-3.86,13.94-5.82,20.9-.91,3.23-1.89,6.45-2.8,9.68-.84,3.02-1.63,6.05-2.44,9.08-.52,1.91-.91,3.87-1.64,5.7-.27.67-1.28,1.28-2.05,1.44-.47.1-1.43-.61-1.63-1.15-.54-1.43-.83-2.97-1.14-4.48-.76-3.7-1.51-7.41-2.22-11.13-.87-4.6-1.66-9.22-2.54-13.82-.96-5-2.03-9.98-2.98-14.98-.73-3.8-1.32-7.63-2.04-11.44-.5-2.68-1.15-5.32-1.66-8-.14-.76-.02-1.56-.02-2.6-1.05.56-1.93.99-2.75,1.48-7.54,4.53-15.08,9.07-22.6,13.62-3.9,2.36-7.75,4.8-11.66,7.15-5.21,3.13-10.47,6.19-15.68,9.32-3.17,1.9-6.29,3.88-9.45,5.8-.56.34-1.17.63-1.77.91-1.01.47-1.89.27-2.5-.68-.58-.92-.65-1.82.21-2.68,4.75-4.73,9.49-9.47,14.22-14.23,3.96-3.99,7.86-8.04,11.83-12.01,9.89-9.9,19.8-19.77,29.71-29.64.46-.45,1.04-.78,1.65-1.24-.33-.04-.63-.09-.92-.09-24.29,0-48.58.04-72.87-.01-16.61-.03-33.22-.19-49.83-.27-17.15-.09-34.29-.14-51.44-.26-11.72-.08-23.45-.27-35.17-.36-6.58-.05-13.16,0-19.74,0-1.83,0-3.66-.09-5.5-.09-32.46,0-64.92,0-97.37,0-17.21,0-34.41,0-51.62-.06-20.31-.08-40.63-.25-60.94-.33-13.54-.05-27.08.01-40.61-.02-3.06,0-6.13-.3-9.19-.32-4.71-.04-9.41.07-14.12.07-9.5,0-19,0-28.5-.02-50.5-.1-100.99-.2-151.49-.33-19.86-.05-39.72-.18-59.58-.27-17.9-.08-35.79-.14-53.69-.23-9.15-.05-18.3-.16-27.45-.24V0c333.33,0,666.67,0,1000,0,0,4.75,0,9.5,0,14.25Z`
  },
  kCzburstwide1: {
    viewBox: [1920, 107],
    path: `m1920,14.25c-35.16.04-70.32.11-105.49.12-71.29.01-142.57-.01-213.86-.02-46.75,0-93.49,0-140.24,0-38.71,0-77.41,0-116.12,0-2.16,0-4.31,0-6.52,0,.96,1.57,1.94,3.13,2.87,4.71,3.23,5.47,6.44,10.95,9.66,16.42,2.08,3.54,4.18,7.08,6.26,10.62,3.15,5.36,6.29,10.72,9.46,16.06,1.27,2.14,2.7,4.19,3.88,6.38.44.81.56,1.9.49,2.84-.03.41-.89,1.01-1.42,1.07-1.09.12-2.04-.09-2.95-1.12-1.63-1.85-3.6-3.4-5.48-5.02-3.79-3.25-7.63-6.44-11.43-9.68-4.66-3.97-9.29-7.96-13.93-11.96-.84-.72-1.62-1.51-2.56-2.39-.5,2.02-.91,3.9-1.43,5.75-.92,3.31-1.91,6.61-2.84,9.92-1.14,4.06-2.22,8.13-3.36,12.19-1.29,4.57-2.66,9.12-3.92,13.69-1.31,4.74-2.54,9.5-3.82,14.25-.66,2.45-1.36,4.89-2.08,7.32-.31,1.05-1.45,1.92-2.43,1.52-.72-.29-1.48-1.2-1.67-1.97-.85-3.54-1.52-7.12-2.22-10.69-.72-3.72-1.39-7.44-2.09-11.17-.7-3.67-1.41-7.34-2.11-11.01-.56-2.92-1.1-5.84-1.66-8.77-.53-2.76-1.09-5.51-1.61-8.28-.96-5.13-1.9-10.26-2.87-15.54-.29.16-.68.36-1.06.59-6.04,3.64-12.08,7.28-18.12,10.91-3.81,2.29-7.62,4.57-11.42,6.86-5.33,3.22-10.66,6.44-15.99,9.67-5.25,3.19-10.5,6.39-15.75,9.58-.28.17-.6.27-.91.39-1.08.42-2.12.57-2.89-.56-.68-.99-.49-2.09.54-3.12,2.48-2.47,4.97-4.92,7.44-7.4,14.2-14.26,28.4-28.52,42.6-42.77,1.56-1.56,3.11-3.14,4.69-4.67.7-.68,1.5-1.26,2.35-1.97-1.11,0-2.13,0-3.16,0-23.62,0-47.25.04-70.87-.01-25.73-.05-51.47-.2-77.2-.28-27.53-.08-55.05-.13-82.58-.19-27.78-.06-55.56-.13-83.34-.2-2.33,0-4.66-.06-7-.07-25.85-.07-51.71-.18-77.56-.2-54.7-.04-109.41-.04-164.11-.05-3.5,0-7,.01-10.5,0-28.48-.09-56.97-.21-85.45-.27-25.83-.05-51.66-.02-77.49-.07-13.37-.03-26.74-.19-40.11-.23-13.79-.04-27.58-.02-41.37-.01-3.28,0-6.57.17-9.85.06-32.45-1.01-64.91-.31-97.37-.41-52.16-.15-104.32-.04-156.48-.09-28.61-.03-57.21-.17-85.82-.24-26.95-.07-53.91-.11-80.86-.17-3.67,0-7.33-.05-11-.08-9.3-.08-18.59-.17-27.89-.25V0h1920v14.25Z`
  },
  kCzburst2: {
    viewBox: [1e3, 80],
    path: `m250.74,19.54c-3.83,0-7.66.02-11.5.02-77.79,0-155.58,0-233.37,0-1.96,0-3.91-.04-5.87-.06V0c333.33,0,666.67,0,1000,0,0,7.33,0,14.67,0,22-2.04.02-4.08.06-6.12.06-131.08,0-262.16,0-393.24,0-95.12,0-190.24,0-285.37,0-2.4,0-4.8,0-7.16,0,1.64,2.11,3.32,4.18,4.91,6.32,1.05,1.41,1.99,2.91,2.99,4.37.28.4.57.8.87,1.18,1.94,2.51,3.89,5.01,5.83,7.51,1.53,1.98,3.07,3.95,4.57,5.95,1.71,2.28,3.35,4.6,5.06,6.87,1.53,2.04,3.14,4.02,4.66,6.06,2.3,3.09,4.55,6.22,6.84,9.32.9,1.22,2.09,2.29,2.72,3.63.49,1.05.33,2.4.37,3.63,0,.18-.45.52-.71.55-1.7.15-3.3.07-4.74-1.15-2.79-2.35-5.69-4.57-8.54-6.85-2.23-1.78-4.45-3.57-6.69-5.34-2.3-1.81-4.62-3.59-6.93-5.39-2.57-2-5.14-4-7.7-6-4.48-3.49-8.95-6.99-13.44-10.46-.58-.45-1.28-.72-2.16-1.21-.52,1.34-1.05,2.59-1.5,3.88-.57,1.64-1.09,3.29-1.58,4.96-.51,1.72-.83,3.51-1.48,5.16-.4,1.01-1.01,1.91-1.27,3.03-.36,1.57-1.03,3.06-1.55,4.59-1.09,3.17-2.19,6.33-3.23,9.51-.72,2.2-1.26,4.47-2.04,6.64-.21.58-.99,1.13-1.62,1.35-.67.23-1.5.14-2.23.02-.36-.06-.85-.44-.96-.78-1.39-4.4-2.72-8.81-4.06-13.22-.7-2.28-1.36-4.57-2.09-6.85-.79-2.51-1.67-4.99-2.44-7.5-.55-1.79-.92-3.64-1.5-5.42-.47-1.44-1.21-2.79-1.68-4.22-.38-1.15-.52-2.37-.82-3.55-.11-.44-.36-.84-.52-1.2-1.48,1.03-2.78,1.99-4.14,2.85-1,.63-2.13,1.07-3.14,1.7-2.21,1.37-4.3,2.94-6.58,4.19-3.15,1.73-6.01,3.94-9.25,5.52-.99.49-1.88,1.18-2.83,1.76-1.16.72-2.34,1.42-3.49,2.16-1.76,1.13-3.48,2.34-5.27,3.42-2.1,1.27-4.29,2.39-6.39,3.65-1.86,1.11-3.64,2.35-5.47,3.51-2.11,1.34-4.24,2.67-6.36,3.99-4.3,2.67-8.57,5.38-12.91,7.98-1.52.91-3.18,1.65-4.85,2.26-.78.28-1.86.2-2.18-.89-.35-1.2-.82-2.46.33-3.57,2.86-2.78,5.67-5.62,8.57-8.36,3.41-3.22,6.93-6.33,10.34-9.56,2.23-2.12,4.32-4.39,6.53-6.54,2.01-1.97,4.09-3.87,6.14-5.8.65.04,1.37.24,1.52-.74h-.01c.34-.33.68-.66,1.01-1,0,0,0,0,0,0,.34-.33.67-.67,1.01-1,0,0,0,0,0,0,.24-.27.47-.53.71-.8,5.57-5.5,11.15-11,16.72-16.5.82-.39,1.66-.73,2.42-1.21.14-.09-.06-.72-.11-1.1.09-.08.18-.16.27-.24.17.27.34.53.57.9.32-.58.42-.91.63-1.13.82-.84,1.67-1.64,2.52-2.46.36-.33.71-.66,1.07-.99-.05-.1-.11-.21-.16-.31-.64.11-1.28.23-1.92.34Z`
  },
  kCzburstwide2: {
    viewBox: [1920, 80],
    path: `m710.99,19.29c-24.91.01-49.83.04-74.74.04-209.82,0-419.64,0-629.46,0-2.26,0-4.52-.05-6.78-.08V0h1920v22c-39.24.03-78.48.08-117.73.08-80.03.01-160.06,0-240.09,0-119.65,0-239.3,0-358.95,0-120.32,0-240.63,0-360.95,0-22.71,0-45.41,0-68.12-.01-2.11,0-4.23,0-6.46,0,.95,1.21,1.86,2.35,2.74,3.51,4.44,5.86,8.87,11.72,13.29,17.6,3.1,4.12,6.15,8.27,9.25,12.39,4.27,5.67,8.57,11.32,12.82,17.01.54.73,1.03,1.64,1.13,2.52.08.65-.36,1.87-.8,1.99-.92.25-2.27.31-2.96-.2-4.05-2.98-7.97-6.14-11.93-9.25-5.55-4.37-11.07-8.77-16.65-13.1-5.37-4.18-10.8-8.28-16.19-12.43-.87-.68-1.65-1.47-2.48-2.22-.54,1.87-1.12,3.89-1.7,5.9-.09.31-.17.63-.28.93-.56,1.61-1.12,3.22-1.69,4.83-.53,1.51-1.09,3-1.62,4.51-.47,1.33-.94,2.67-1.4,4-.87,2.55-1.74,5.1-2.58,7.66-1.16,3.56-2.27,7.14-3.44,10.7-.34,1.04-1.09,1.67-2.25,1.61-1.04-.06-1.81-.19-2.28-1.53-1.57-4.46-2.68-9.05-4.31-13.48-.6-1.63-1.5-3.21-1.78-4.89-.47-2.89-1.66-5.54-2.39-8.34-.34-1.32-.96-2.56-1.35-3.87-.44-1.47-.48-3.12-1.18-4.43-1.09-2.04-1.08-4.37-1.99-6.42-2.51,1.56-4.95,3.1-7.4,4.61-4.85,3-9.7,6-14.55,8.99-8.74,5.38-17.48,10.74-26.22,16.11-5.94,3.65-11.88,7.29-17.82,10.93-.87.54-1.73,1.09-2.62,1.61-.46.27-.95.51-1.44.7-.95.38-1.96.63-2.68-.35-.82-1.11-.63-2.72.28-3.59,3.43-3.27,6.85-6.54,10.28-9.81,1.01-.91,2.02-1.82,3.03-2.73,1.55-1.5,3.1-3,4.66-4.5,2.63-2.54,5.27-5.07,7.91-7.6,1.8-1.72,3.61-3.44,5.41-5.16,1.26-1.17,2.52-2.33,3.77-3.5,4.66-4.47,9.33-8.95,13.99-13.42,1.58-1.52,3.16-3.05,4.75-4.57.74-.59,1.48-1.19,2.22-1.78,1.31-1.22,2.61-2.44,3.92-3.67l-.26-.32c-.64.09-1.28.18-1.92.27Z`
  },
  kCzcrooked: {
    viewBox: [1e3, 112],
    path: `m1000,73.25c-21.89.12-43.78.29-65.67.35-22.37.06-44.74.01-67.11.01-17.54,0-35.08,0-52.62,0-.82,0-1.65,0-2.6,0v1.36c0,11.21,0,22.41,0,33.62,0,2.52-1.54,4.35-3.54,4.15-1.13-.11-2.25-.37-3.38-.55-2.98-.49-5.96-.98-8.94-1.47-2.72-.45-5.44-.9-8.16-1.33-2.97-.48-5.95-.93-8.92-1.41-3.27-.52-6.53-1.05-9.79-1.57-3.09-.49-6.19-.93-9.27-1.43-2.6-.43-5.19-.94-7.79-1.37-3.42-.56-6.84-1.08-10.26-1.62-2.9-.45-5.81-.9-8.71-1.36-2.89-.46-5.79-.92-8.68-1.41-3.05-.51-6.08-1.08-9.13-1.57-3.22-.51-6.45-.94-9.68-1.43-2.17-.33-4.33-.74-6.5-1.09-2.46-.39-4.92-.74-7.37-1.15-2.29-.38-4.56-.83-6.84-1.22-2.16-.37-4.32-.69-6.48-1.03-2.97-.47-5.93-.95-8.9-1.42-2.91-.45-5.83-.87-8.74-1.33-2.14-.34-4.27-.72-6.41-1.08-2.38-.4-4.75-.8-7.13-1.19-3.45-.57-6.9-1.15-10.36-1.68-2.5-.39-5.01-.67-7.51-1.07-2.49-.39-4.96-.87-7.44-1.29-2.41-.41-4.83-.79-7.25-1.19-2.92-.48-5.84-1-8.76-1.46-3-.47-6.02-.84-9.01-1.31-3.1-.49-6.18-1.06-9.28-1.58-2.89-.48-5.78-.95-8.67-1.41-3.38-.54-6.76-1.1-10.14-1.62-2.57-.4-5.16-.71-7.73-1.13-3.01-.5-6-1.1-9.01-1.61-2.49-.42-4.99-.76-7.48-1.16-2.29-.37-4.56-.78-6.85-1.14-2.9-.46-5.81-.87-8.71-1.33-3.21-.51-6.41-1.08-9.62-1.58-3.18-.5-6.36-.94-9.54-1.44-2.57-.41-5.12-.89-7.69-1.3-2.61-.42-5.23-.77-7.84-1.19-2.53-.4-5.06-.85-7.59-1.28-2.77-.48-5.54-.98-8.32-1.44-3.1-.51-6.2-1-9.31-1.49-2.77-.44-5.55-.85-8.32-1.29-2.73-.43-5.45-.91-8.18-1.33-3.15-.49-6.32-.91-9.46-1.42-3.13-.51-6.24-1.12-9.37-1.63-2.91-.48-5.82-.9-8.73-1.36-3.3-.52-6.59-1.06-9.89-1.58-3.05-.48-6.11-.93-9.17-1.42-2.72-.44-5.44-.92-8.16-1.38-2.7-.46-5.39-.92-8.09-1.37-2.52-.42-5.05-.84-7.58-1.24-3.25-.52-6.51-1.01-9.76-1.52-2.74-.43-5.47-.88-8.2-1.33-4.16-.7-8.32-1.43-12.48-2.1-4.33-.71-8.67-1.38-13.02-2.04-4.56-.69-9.14-1.3-13.7-2.03-3.05-.49-6.07-1.18-9.12-1.68-2.97-.49-5.97-.85-8.95-1.3-3.34-.51-6.67-1.04-10-1.58-3.3-.54-6.59-1.11-9.89-1.67-3.41-.58-6.82-1.18-10.23-1.72-3.49-.55-7-.99-10.49-1.55-3.09-.49-6.17-1.11-9.26-1.61-4.06-.66-8.14-1.24-12.21-1.88-3.27-.52-6.52-1.09-9.79-1.62-2.6-.42-5.2-.8-7.79-1.19,0,1.65,0,3.14,0,4.62.01,10.75.04,21.5.02,32.25,0,3.16-1.41,4.45-4.59,4.45-34-.02-67.99-.02-101.99-.02-39.08,0-78.16,0-117.23-.01-1.2,0-2.41.02-3.61.03V0h1000v73.25Z`
  },
  kCzcrookedwide: {
    viewBox: [1920, 112],
    path: `m1920,73.5c-28.37.02-56.75.05-85.12.07-33.42.01-66.83.02-100.25.02-29.87,0-59.75-.01-89.62-.01-30.08,0-60.16.01-90.25.01-36,0-72-.01-108-.01-26.92,0-53.83.01-80.75.01-30.5,0-61,0-91.5,0-.79,0-1.58,0-2.53,0v1.28c0,11.29,0,22.58.01,33.87,0,1.24-.37,2.3-1.27,3.13-1.24,1.14-2.78.72-4.16.54-3.38-.45-6.74-1.09-10.11-1.65-2.02-.33-4.03-.66-6.05-.98-2.14-.35-4.28-.69-6.41-1.04-2.95-.49-5.9-1-8.86-1.47-3.31-.52-6.63-.98-9.94-1.51-2.91-.46-5.8-.99-8.71-1.47-2.19-.36-4.39-.68-6.58-1.03-2.3-.36-4.6-.74-6.91-1.1-2.55-.4-5.11-.78-7.66-1.19-2.24-.36-4.47-.75-6.71-1.12-3.27-.54-6.55-1.05-9.82-1.6-1.97-.33-3.93-.73-5.91-1.03-3.33-.51-6.68-.95-10.01-1.47-3.64-.57-7.27-1.23-10.9-1.82-4.66-.75-9.33-1.45-13.99-2.2-3.41-.55-6.8-1.17-10.2-1.72-3.81-.61-7.64-1.14-11.46-1.77-3.94-.64-7.85-1.4-11.79-2.01-5.07-.79-10.15-1.45-15.22-2.25-2.79-.44-5.54-1.11-8.32-1.57-3.64-.61-7.3-1.1-10.95-1.66-2.46-.38-4.91-.83-7.37-1.22-3.83-.61-7.68-1.16-11.51-1.78-3.18-.51-6.35-1.12-9.54-1.63-3.52-.57-7.06-1.06-10.59-1.62-2.54-.4-5.07-.88-7.61-1.28-5.3-.84-10.62-1.63-15.92-2.49-2.92-.47-5.82-1.06-8.74-1.53-4.31-.68-8.64-1.27-12.95-1.96-3.49-.56-6.95-1.25-10.43-1.81-3.73-.6-7.47-1.1-11.2-1.68-2.55-.4-5.08-.87-7.63-1.28-3.13-.5-6.27-.95-9.4-1.47-3.12-.51-6.22-1.11-9.34-1.6-3.2-.51-6.42-.91-9.62-1.41-3.17-.49-6.34-1.06-9.51-1.58-2.92-.48-5.85-.93-8.77-1.41-2.97-.49-5.94-1.02-8.92-1.49-3.37-.53-6.76-.97-10.12-1.52-2.79-.45-5.55-1.05-8.34-1.51-3.81-.62-7.64-1.15-11.45-1.76-3.65-.58-7.29-1.21-10.94-1.79-3.06-.49-6.14-.92-9.2-1.43-2.77-.46-5.51-1.03-8.28-1.47-3.5-.55-7.01-.99-10.51-1.53-3.18-.5-6.36-1.07-9.53-1.62-3.49-.6-6.98-1.25-10.48-1.8-4.18-.65-8.37-1.18-12.55-1.84-4.33-.69-8.63-1.51-12.95-2.2-4.99-.81-10-1.52-15-2.32-3.24-.52-6.46-1.16-9.69-1.67-2.96-.48-5.94-.83-8.9-1.3-2.47-.39-4.92-.89-7.38-1.28-3.27-.52-6.56-.96-9.84-1.47-1.98-.31-3.95-.72-5.93-1.04-4.7-.75-9.4-1.46-14.1-2.21-5.15-.82-10.3-1.65-15.45-2.5-4-.66-8.01-1.28-11.99-2.04-1.07-.2-1.16.12-1.14.99.07,4.46.13,8.91.14,13.37.02,7.29,0,14.58,0,21.87,0,.66-.03,1.33-.12,1.99-.21,1.58-1.12,2.58-2.69,2.84-.94.16-1.9.2-2.86.2-27,0-54,0-80.99,0-40.04,0-80.08,0-120.12,0-39.91,0-79.83,0-119.74,0-40.04,0-80.08,0-120.12,0-40.04,0-80.08,0-120.12,0-40.08,0-80.16-.02-120.24-.03-.13,0-.26.05-.39.07C0,40.33,0,20.17,0,0h1920v73.5Z`
  },
  kCzstepped: {
    viewBox: [1e3, 167],
    path: `m0,96.25V0c333.33,0,666.67,0,1000,0,0,33,0,66,0,99-.64.08-1.31.09-1.92.27-2.26.65-4.5,1.36-6.74,2.05-6.27,1.92-12.54,3.82-18.8,5.77-5.41,1.69-10.79,3.47-16.2,5.15-4.42,1.38-8.88,2.65-13.31,4.01-3.91,1.2-7.8,2.48-11.71,3.7-4.08,1.28-8.17,2.55-12.27,3.78-4.79,1.45-9.59,2.83-14.38,4.29-3.3,1.01-6.57,2.15-9.87,3.17-4.24,1.32-8.5,2.55-12.73,3.87-4.43,1.37-8.83,2.82-13.26,4.18-4.8,1.47-9.64,2.81-14.44,4.31-4.98,1.55-9.91,3.27-14.9,4.82-4.23,1.32-8.51,2.44-12.74,3.75-4.78,1.48-9.51,3.11-14.28,4.61-5.65,1.77-11.33,3.47-17,5.19-6.11,1.86-12.21,3.76-18.34,5.56-.96.28-2.1.38-3.06.15-2.06-.49-4.04-1.27-6.07-1.89-5.47-1.67-10.94-3.33-16.41-4.99-5.81-1.76-11.63-3.51-17.44-5.3-5.51-1.7-11.01-3.45-16.51-5.17-3.09-.97-6.18-1.95-9.28-2.9-4.79-1.47-9.58-2.93-14.37-4.4-5.19-1.59-10.37-3.18-15.56-4.75-2.86-.87-5.74-1.68-8.6-2.56-2.75-.85-5.47-1.78-8.22-2.62-3.93-1.21-7.89-2.35-11.82-3.57-3.35-1.04-6.68-2.17-10.03-3.21-4.7-1.45-9.43-2.82-14.13-4.26-4.18-1.28-8.34-2.65-12.52-3.94-3.97-1.22-7.95-2.37-11.92-3.58-2.8-.85-5.58-1.78-8.38-2.63-4.52-1.39-9.05-2.74-13.56-4.13-5.66-1.74-11.32-3.5-16.99-5.23-5.64-1.71-11.3-3.36-16.93-5.09-3.65-1.12-7.26-2.36-10.91-3.49-4.68-1.44-9.39-2.81-14.07-4.24-4.21-1.29-8.39-2.63-12.59-3.93-6.25-1.93-12.5-3.85-18.76-5.77-5.44-1.67-10.88-3.37-16.33-5.02-5.57-1.69-11.17-3.29-16.73-5-5.44-1.67-10.85-3.43-16.28-5.13-4.76-1.5-9.53-2.99-14.3-4.45-5.41-1.65-10.84-3.23-16.25-4.9-4.13-1.28-8.22-2.67-12.35-3.96-4.96-1.54-9.94-3.03-14.92-4.52-5.4-1.62-10.82-3.17-16.22-4.82-4.81-1.47-9.58-3.05-14.38-4.55-6.25-1.96-12.51-3.89-18.77-5.83-4.89-1.51-9.77-3.02-14.66-4.53-3.21-.99-6.41-1.99-9.62-2.97-1.82-.55-3.67-1.03-5.49-1.59-3.99-1.22-7.98-2.48-11.97-3.72-2.55-.79-5.1-1.56-7.65-2.34-2.54-.78-5.06-1.61-7.62-2.32-.68-.19-1.51-.14-2.2.05-2.02.55-4,1.25-6.01,1.83-3.04.89-6.12,1.68-9.15,2.6-3.64,1.1-7.23,2.33-10.87,3.41-5.52,1.65-11.08,3.17-16.6,4.83-5.62,1.68-11.2,3.48-16.81,5.19-3.96,1.2-7.95,2.32-11.91,3.5-3,.89-6,1.83-9,2.74-2.91.88-5.83,1.73-8.74,2.62-3.34,1.03-6.67,2.11-10.01,3.12-4.16,1.26-8.34,2.47-12.51,3.71-4.98,1.49-9.96,3.01-14.95,4.49-7.19,2.13-14.38,4.23-21.57,6.36-6.42,1.9-12.84,3.81-19.24,5.75-5.41,1.63-10.8,3.34-16.22,4.96-5.99,1.79-12.02,3.49-18.01,5.29-4.85,1.45-9.66,3-14.51,4.47-3.99,1.21-8.01,2.32-12,3.53-3.64,1.11-7.24,2.34-10.89,3.43-5.56,1.66-11.15,3.21-16.7,4.87-4.44,1.33-8.84,2.79-13.27,4.14-1.4.43-2.86.69-4.29,1.03Z`
  },
  kCzsteppedwide: {
    viewBox: [1920, 167],
    path: `m0,96.5V0c640,0,1280,0,1920,0,0,33.17,0,66.33,0,99.5-2.28.31-4.55.61-6.83.93-2.52.36-5.03.75-7.54,1.13-3.01.46-6.01.94-9.02,1.38-3.73.54-7.47,1.03-11.2,1.55-1.85.26-3.7.51-5.54.83-4.11.73-8.21,1.53-12.32,2.24-1.63.28-3.3.32-4.94.58-2.49.4-4.96.92-7.45,1.35-3.1.52-6.21.99-9.31,1.5-2.96.49-5.91,1.03-8.88,1.5-3.14.5-6.31.87-9.44,1.43-2.41.43-4.76,1.16-7.18,1.55-2.84.46-5.72.66-8.58,1.04-1.86.24-3.71.59-5.57.89-2.41.39-4.82.79-7.23,1.19-2.09.34-4.18.7-6.28,1.03-2.97.47-5.95.91-8.92,1.38-2.82.44-5.65.88-8.46,1.38-1.94.34-3.84.92-5.79,1.13-3.01.31-5.95.98-9,1.16-4.28.25-8.5,1.51-12.75,2.29-2.99.54-5.98,1.24-9,1.43-5.11.33-10.05,1.65-15.09,2.37-4.6.65-9.16,1.52-13.74,2.26-3.87.63-7.75,1.19-11.63,1.81-3.71.59-7.42,1.24-11.14,1.83-4.05.64-8.13,1.12-12.15,1.92-3.46.69-6.92,1.18-10.43,1.51-2.83.27-5.63.93-8.45,1.39-4.44.72-8.88,1.43-13.32,2.13-1.71.27-3.42.46-5.13.75-3.14.54-6.26,1.17-9.4,1.69-3.32.55-6.65,1.03-9.97,1.54-.97.15-1.94.31-2.9.46-2.9.45-5.81.9-8.71,1.35-4.2.65-8.27,1.94-12.55,2.26-3.09.23-6.17.83-9.23,1.38-3.3.59-6.55,1.44-9.86,1.95-3.32.51-6.69.63-10.01,1.1-4.19.6-8.35,1.39-12.52,2.1-4.49.77-8.95,1.76-13.47,2.24-3.59.38-7.06,1.17-10.57,1.9-2.63.54-5.31.89-7.98,1.22-2.06.26-4.18.11-6.19.56-6.78,1.51-13.61,2.59-20.47,3.61-4.84.72-9.54-.24-14.31-.23-.15,0-.31-.12-.47-.15-2.04-.47-4.07-1.01-6.12-1.37-4.01-.7-8.02-1.33-12.05-1.93-1.87-.28-3.78-.29-5.64-.6-2.39-.4-4.74-1.02-7.12-1.47-1.76-.33-3.55-.48-5.31-.78-3.21-.54-6.39-1.37-9.61-1.63-2.53-.21-5.01-.61-7.5-1.05-2.33-.42-4.69-.69-7.02-1.1-2.3-.41-4.57-1.09-6.88-1.34-4.05-.43-8.09-.81-12.02-1.98-1.09-.33-2.25-.44-3.38-.6-2.74-.37-5.48-.69-8.22-1.06-2.01-.27-4.01-.62-6.02-.89-1.62-.22-3.28-.26-4.88-.57-3.89-.77-7.74-1.68-11.63-2.46-1.35-.27-2.75-.29-4.12-.48-2.89-.39-5.79-.78-8.67-1.23-3.6-.58-7.19-1.27-10.8-1.83-2.57-.4-5.18-.58-7.74-1.01-3.68-.61-7.34-1.37-11.02-2.01-1.53-.26-3.13-.17-4.61-.57-2.68-.72-5.33-1.34-8.13-1.38-1.71-.03-3.42-.35-5.11-.64-4.4-.75-8.77-1.79-13.2-2.26-3.49-.37-6.9-1.03-10.34-1.62-2.87-.49-5.74-.96-8.61-1.46-1.84-.32-3.65-.82-5.5-.99-4.53-.4-9-1.11-13.45-2.05-3.1-.65-6.26-1-9.4-1.46-2.5-.37-5.01-.68-7.51-1.05-1.36-.2-2.71-.44-4.06-.67-5.53-.93-11.06-1.88-16.59-2.79-1.45-.24-2.94-.26-4.38-.51-2.54-.44-5.06-1.04-7.61-1.47-3.37-.58-6.75-1.05-10.12-1.59-2.99-.48-5.97-1-8.97-1.46-.65-.1-1.34.09-1.98-.04-3.25-.62-6.48-1.37-9.74-1.94-2.4-.42-4.84-.65-7.27-.97-1.53-.2-3.08-.35-4.6-.62-2.55-.45-5.07-1.03-7.62-1.46-3.28-.56-6.58-1.01-9.87-1.53-3.05-.48-6.09-.99-9.13-1.49-1.66-.28-3.31-.6-4.96-.87-2.25-.37-4.49-.73-6.75-1.05-2.5-.35-5-.64-7.5-.99-1.45-.2-2.89-.43-4.33-.69-3.17-.59-6.33-1.26-9.51-1.8-2.57-.43-5.17-.69-7.75-1.08-2.88-.44-5.75-.95-8.64-1.41-2.72-.43-5.45-.83-8.17-1.26-2.57-.41-5.14-.85-7.72-1.26-1.84-.3-3.69-.55-5.53-.86-2.16-.37-4.32-.82-6.48-1.16-2.74-.44-5.48-.81-8.22-1.2-1.37-.2-2.76-.33-4.12-.56-2.24-.39-4.47-.91-6.72-1.25-2.56-.39-5.16-.55-7.72-.97-4.88-.79-9.73-1.73-14.6-2.54-3.34-.55-6.8-.66-10.04-1.57-3.97-1.12-8.08-.97-12.05-1.87-2.37-.54-4.87-.55-7.21-1.2-3.49-.96-7.05-1.31-10.61-1.79-1.61-.22-3.24-.39-4.84-.67-2.48-.43-4.93-.97-7.41-1.38-2.57-.43-5.16-.75-7.74-1.14-3.87-.59-7.74-1.2-11.6-1.83-2.97-.48-5.93-.99-8.89-1.48-3.05-.5-6.11-1-9.17-1.49-1.84-.3-3.69-.56-5.53-.88-2.23-.38-4.45-.84-6.69-1.18-2.64-.4-5.31-.68-7.95-1.07-3.94-.59-7.87-1.24-11.8-1.86-2.59-.41-5.18-.75-7.76-1.2-3.18-.56-6.32-1.29-9.51-1.78-2.99-.46-6.08-.4-9-1.12-4.05-.99-8.12-1.57-12.26-1.93-1.54-.13-3.08-.38-4.61-.64-2.47-.43-4.92-.94-7.39-1.39-2.71-.5-5.43-.98-8.14-1.45-2.09-.36-4.18-.71-6.28-1-2.91-.4-5.86-.64-8.75-1.15-4.39-.77-8.74-1.79-13.12-2.57-1.71-.3-3.5-.1-5.21-.38-3.68-.58-7.32-1.37-11-1.98-3.26-.55-6.55-.97-9.82-1.46-3.37-.5-6.74-.97-10.1-1.52-2.96-.49-5.91-1.06-8.85-1.61-2.35-.44-4.68-1.2-7.04-1.27-4.12-.12-8.05-1.3-12.09-1.82-3.62-.47-7.2-1.17-10.81-1.75-2.01-.33-4.01-.65-6.02-.96-2.34-.36-4.68-.71-7.02-1.08-2.31-.36-4.69-.48-6.9-1.16-2.86-.89-5.81-.73-8.68-1.29-1.9-.37-3.83-.62-5.74-.95-2.94-.51-5.87-1.09-8.81-1.58-2.88-.48-5.78-.89-8.67-1.34-2.48-.39-4.96-.81-7.44-1.18-3.52-.53-7.13-.75-10.56-1.64-2.71-.7-5.44-.85-8.15-1.3-1.86-.31-3.85-.08-5.63-.61-4.47-1.34-9.07-1.75-13.64-2.43-2.11-.31-4.22-.6-6.32-.96-2.73-.47-5.44-1.07-8.18-1.49-2.81-.43-5.65-.68-8.47-1.07-3.47-.48-6.92-1.02-10.38-1.54-.16-.65-.36-1.17-1.03-.36-2.78-.54-5.55-1.16-8.34-1.58-3.79-.57-7.6-.96-11.39-1.49-2.42-.34-4.82-.76-7.22-1.2-2.3-.42-4.58-1.02-6.89-1.37-3.69-.55-7.42-.88-11.11-1.46-3.59-.57-7.14-1.41-10.73-2-3.45-.57-6.93-.98-10.4-1.46-1.62-.22-3.31-.23-4.84-.73-2.04-.68-4-.82-6.09-.45-2.57.46-5.15.8-7.73,1.18-2.1.31-4.22.52-6.31.89-3.63.65-7.22,1.49-10.86,2.06-3.15.49-6.37.61-9.52,1.09-3.54.54-7.04,1.31-10.56,1.95-2.88.52-5.75,1.07-8.64,1.46-3.35.45-6.73.69-10.08,1.12-2.27.29-4.61.48-6.76,1.2-3.17,1.07-6.46,1.08-9.68,1.68-3.28.61-6.63.84-9.94,1.35-4.47.69-8.93,1.5-13.39,2.21-2.49.4-5,.68-7.5,1.05-3.15.46-6.4.63-9.42,1.54-3.14.94-6.36.73-9.49,1.38-3.51.73-7.07,1.23-10.61,1.83-3.22.55-6.44,1.14-9.67,1.62-2.92.43-5.86.63-8.77,1.09-4.99.79-9.94,1.75-14.93,2.53-3.62.57-7.28.94-10.91,1.46-1.84.26-3.66.63-5.49.95-3.79.68-7.56,1.45-11.37,2.02-3.25.49-6.58.55-9.8,1.14-6.27,1.16-12.49,2.5-18.89,2.96-4.21.3-8.36,1.42-12.54,2.16-3.3.59-6.59,1.23-9.9,1.72-3.06.45-6.15.72-9.23,1.08-1.39.16-2.8.28-4.17.55-3.02.6-6.01,1.41-9.05,1.9-3.96.64-7.95,1.01-11.93,1.55-2.27.31-4.56.58-6.77,1.12-3.64.89-7.32,1.5-11.04,1.9-1.97.21-3.95.34-5.9.64-2.41.37-4.79.9-7.2,1.32-2.51.44-5.02.82-7.53,1.23-2.49.41-4.97.87-7.46,1.24-2.19.32-4.4.48-6.58.84-3,.49-5.97,1.21-8.97,1.64-3.31.48-6.67.63-9.98,1.14-6.79,1.05-13.55,2.25-20.33,3.37-1.29.21-2.58.36-3.87.54-1.77.25-3.55.46-5.32.76-4.19.72-8.35,1.54-12.55,2.19-2.1.33-4.28.2-6.37.56-5.29.92-10.56,2.01-15.84,3.01-1.04.2-2.11.32-3.16.45-2.91.36-5.84.64-8.74,1.07-3.98.6-7.93,1.33-11.9,1.97-4.18.68-8.36,1.31-12.54,1.98-2.58.41-5.15.86-7.73,1.28-3.47.57-6.93,1.16-10.4,1.71-1.92.31-3.86.52-5.78.83-2.17.35-4.33.82-6.5,1.15-2.74.42-5.49.73-8.23,1.14-2.8.42-5.59.93-8.4,1.36-2.99.46-5.97,1-8.98,1.29-3.26.31-6.4,1.66-9.75,1.2Z`
  }
};

// ../astro-tractstack/templates/src/utils/compositor/breakColours.ts
function computeBreakColours(aboveColour, belowColour, variant) {
  const above = aboveColour || "white";
  const below = belowColour || "white";
  const isFlipped = SvgBreaks[`kCz${variant}`]?.flipped || false;
  return {
    bgColour: tailwindToHex(isFlipped ? above : below, null),
    svgFill: tailwindToHex(
      isFlipped ? below : above === below ? "black" : above,
      null
    )
  };
}

// ../astro-tractstack/templates/src/utils/compositor/striping.ts
var STRIPING_META_KEY = "striping";
function parseStriping(value) {
  if (!value || typeof value !== "object") return null;
  const colours = value.colours;
  if (!Array.isArray(colours) || colours.length !== 2) return null;
  const [first, second] = colours;
  if (typeof first !== "string" || typeof second !== "string") return null;
  if (!first || !second) return null;
  return [first, second];
}
function computeStriping(panes, pair) {
  const result = {};
  if (!pair) return result;
  const shown = [];
  let place = 0;
  panes.forEach((pane, index) => {
    if (pane.isBreak) return;
    const stripe = pair[place % 2];
    place += 1;
    result[pane.id] = { background: stripe };
    shown[index] = pane.ownColour || stripe;
  });
  panes.forEach((pane, index) => {
    if (!pane.isBreak) return;
    let above;
    for (let i = index - 1; i >= 0 && above === void 0; i--) {
      if (!panes[i].isBreak) above = shown[i];
    }
    let below;
    for (let i = index + 1; i < panes.length && below === void 0; i++) {
      if (!panes[i].isBreak) below = shown[i];
    }
    const { bgColour, svgFill } = computeBreakColours(
      above,
      below,
      pane.breakVariant || ""
    );
    result[pane.id] = { background: bgColour, fill: svgFill };
  });
  return result;
}

// ../astro-tractstack/templates/src/utils/actions/lispLexer.ts
init_define_import_meta_env();
var DOUBLEQUOTE = [`"`];
var BRACKETLEFT = `(`;
var BRACKETRIGHT = `)`;
var SEMICOLON = `;`;
var NEWLINE = `
`;
var WHITESPACE = [` `, `
`, `	`];
function lispLexer(payload = ``, inString = false) {
  const tokens = [];
  let curToken = ``;
  for (let i = 0; i < payload.length; i++) {
    const char = payload.charAt(i);
    if (DOUBLEQUOTE.includes(char) && inString === false) {
      const [tokenized, remaining] = lispLexer(payload.substring(i + 1), true);
      tokens.push(tokenized);
      payload = remaining;
      i = -1;
    } else if (DOUBLEQUOTE.includes(char)) {
      if (curToken.length) {
        tokens.push(+curToken || curToken);
      }
      return [tokens, payload.substring(i + 1)];
    } else if (char === BRACKETLEFT) {
      const [tokenized, remaining] = lispLexer(payload.substring(i + 1));
      tokens.push(tokenized);
      payload = remaining;
      i = -1;
    } else if (char === BRACKETRIGHT) {
      if (curToken.length) {
        tokens.push(+curToken || curToken);
      }
      return [tokens, payload.substring(i + 1)];
    } else if (char === SEMICOLON) {
      while (payload.charAt(i) !== NEWLINE) {
        i++;
      }
    } else if (WHITESPACE.includes(char) && inString !== true) {
      if (curToken.length) {
        tokens.push(+curToken || curToken);
      }
      curToken = ``;
    } else {
      curToken += char;
    }
  }
  return [tokens, ``];
}

// ../astro-tractstack/templates/src/utils/actions/preParse_Action.ts
init_define_import_meta_env();
var preParseAction = (payload, slug, isContext, config) => {
  const thisPayload = payload && payload[0] || false;
  const command = thisPayload && thisPayload[0] && thisPayload[0][0] || null;
  const parameters = thisPayload && thisPayload[0] && thisPayload[0][1] || null;
  const parameterOne = parameters && parameters[0] || null;
  const parameterTwo = parameters && parameters[1] || null;
  const parameterThree = parameters && parameters[2] || null;
  switch (command) {
    case `declare`:
    case `identifyAs`:
    case `modal`:
      return ``;
    case `goto`:
      switch (parameterOne) {
        case `sandbox`:
          return `/sandbox`;
        case `storykeep`:
          if (parameterTwo) {
            switch (parameterTwo) {
              case `dashboard`:
                return `/storykeep`;
              case `settings`:
                return `/storykeep/settings`;
              case `login`:
                return `/storykeep/login?force=true`;
              case `logout`:
                return `/storykeep/logout`;
              default:
                console.log(`LispActionPayload preParse misfire`, payload);
            }
          }
          if (!isContext) return `/${slug}/edit`;
          return `/context/${slug}/edit`;
        case `home`:
          return `/`;
        case `concierge`:
          return `/concierge/${parameterTwo}`;
        case `context`:
          return `/context/${parameterTwo}`;
        //case `product`:
        //  return `/products/${parameterTwo}`;
        case `storyFragment`:
          if (parameterTwo !== config.HOME_SLUG) return `/${parameterTwo}`;
          return `/`;
        case `storyFragmentPane`:
          if (parameterTwo && parameterThree) {
            if (parameterTwo !== config.HOME_SLUG)
              return `/${parameterTwo}#${parameterThree}`;
            return `/#${parameterThree}`;
          }
          console.log(
            `LispActionPayload preParse misfire on goto storyFragmentPane`,
            parameterTwo,
            parameterThree
          );
          break;
        case `bunny`:
          if (parameterTwo && parameterThree)
            return `/${parameterTwo}?t=${parameterThree}s`;
          return null;
        case `url`:
          return parameterTwo;
        default:
          console.log(`LispActionPayload preParse misfire on goto`, payload);
      }
      break;
    default:
      console.log(`LispActionPayload preParse misfire`, payload);
      break;
  }
  return ``;
};

// ../astro-tractstack/templates/src/types/compositorTypes.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/stores/nodes.ts
var blockedClickNodes = /* @__PURE__ */ new Set(["em", "strong", "span"]);
var ROOT_NODE_NAME = "root";
var UNDO_REDO_HISTORY_CAPACITY = 500;
function strippedStyles(obj) {
  return Object.fromEntries(
    Object.entries(obj).map(([key, value]) => [key, value[0]])
  );
}
function addHoverPrefix(str) {
  return str.split(" ").map((word) => `hover:${word}`).join(" ");
}
var NodesContext2 = class {
  constructor() {
  }
  notifications = new NotificationSystem();
  allNodes = atom(/* @__PURE__ */ new Map());
  parentNodes = atom(/* @__PURE__ */ new Map());
  hasTitle = atom(false);
  hasPanes = atom(false);
  isTemplate = atom(false);
  rootNodeId = atom("");
  clickedNodeId = atom("");
  ghostTextActiveId = atom("");
  clickedParentLayer = atom(null);
  activePaneMode = atom({
    paneId: "",
    mode: "",
    panel: ""
  });
  editingNodeId = atom(null);
  history = new NodesHistory(this, UNDO_REDO_HISTORY_CAPACITY);
  toolModeValStore = map({
    value: "text"
  });
  toolAddModeStore = map({
    value: "p"
  });
  /**
   * Sets an edit lock on a specific node to prevent re-renders during editing
   * @param nodeId - The node ID to lock, or null to clear the lock
   */
  setEditLock(nodeId) {
    this.editingNodeId.set(nodeId);
  }
  /**
   * Checks if a specific node is currently edit-locked
   * @param nodeId - The node ID to check
   * @returns true if the node is locked for editing
   */
  isEditLocked(nodeId) {
    return this.editingNodeId.get() === nodeId;
  }
  /**
   * Clears the current edit lock
   */
  clearEditLock() {
    this.editingNodeId.set(null);
  }
  /**
   * Cleanup method to handle orphaned edit locks
   */
  cleanupEditState() {
    const editingId = this.editingNodeId.get();
    if (editingId) {
      const node = this.allNodes.get().get(editingId);
      if (!node) {
        this.clearEditLock();
      }
    }
  }
  notifyNode(nodeId, payload) {
    if (this.isEditLocked(nodeId)) {
      const node = this.allNodes.get().get(nodeId);
      if (node && node.parentId) {
        const parentNodeToNotify = this.nodeToNotify(nodeId, node.nodeType);
        if (parentNodeToNotify && parentNodeToNotify !== nodeId) {
          this.notifyNode(parentNodeToNotify, payload);
        }
      }
      return;
    }
    let notifyNodeId = nodeId;
    if (notifyNodeId === this.rootNodeId.get()) {
      notifyNodeId = ROOT_NODE_NAME;
    }
    if (nodeId === `root`) startLoadingAnimation();
    this.updateHasPanesStatus();
    this.notifications.notify(notifyNodeId, payload);
    if (notifyNodeId === ROOT_NODE_NAME) {
      const rootId = this.rootNodeId.get();
      for (const id of [rootId, ...this.getChildNodeIDs(rootId)]) {
        this.notifyStripedPanes(id);
      }
    } else if (this.allNodes.get().get(notifyNodeId)?.nodeType === "StoryFragment") {
      this.notifyStripedPanes(notifyNodeId);
    }
  }
  // --- Page meta and striping ---------------------------------------------
  // Tells every pane of a page to draw again, when the page is striped (or
  // always, with `always`).
  notifyStripedPanes(pageId, always = false) {
    const page = this.allNodes.get().get(pageId);
    if (!page || page.nodeType !== "StoryFragment") return;
    if (!always && !parseStriping(page.meta?.[STRIPING_META_KEY])) return;
    for (const paneId of page.paneIds || []) {
      this.notifications.notify(paneId);
    }
  }
  // Sets one key of a page's meta, or removes it with null. One undo step
  // that marks the page changed; the key is remembered so the save sends it.
  // Nothing when the value is what the page already has.
  setPageMeta(pageId, key, value) {
    const page = this.allNodes.get().get(pageId);
    if (!page || page.nodeType !== "StoryFragment") return;
    const current = page.meta?.[key];
    if (value === null ? current === void 0 : isDeepEqual(current, value)) {
      return;
    }
    const before = cloneDeep(page);
    const meta = { ...page.meta || {} };
    if (value === null) delete meta[key];
    else meta[key] = cloneDeep(value);
    const after = cloneDeep({
      ...page,
      meta,
      metaChanged: Array.from(/* @__PURE__ */ new Set([...page.metaChanged || [], key])),
      isChanged: true
    });
    if (Object.keys(meta).length === 0) delete after.meta;
    const install = (ctx, node) => {
      const current2 = ctx.allNodes.get().get(pageId);
      if (!current2) return;
      const next = { ...current2, isChanged: true };
      if (node.meta) next.meta = cloneDeep(node.meta);
      else delete next.meta;
      next.metaChanged = Array.from(
        /* @__PURE__ */ new Set([...current2.metaChanged || [], key])
      );
      const newNodes = new Map(ctx.allNodes.get());
      newNodes.set(pageId, next);
      ctx.allNodes.set(newNodes);
      ctx.notifyNode(pageId);
      ctx.notifyStripedPanes(pageId, true);
    };
    install(this, after);
    if (this.isTemplate.get()) return;
    this.history.addPatch({
      op: 2 /* REPLACE */,
      undo: (ctx) => install(ctx, before),
      redo: (ctx) => install(ctx, after)
    });
  }
  // The page a pane is on in this context, if it is on one.
  pageOfPane(paneId) {
    const pane = this.allNodes.get().get(paneId);
    if (!pane?.parentId) return void 0;
    const page = this.allNodes.get().get(pane.parentId);
    return page?.nodeType === "StoryFragment" ? page : void 0;
  }
  // What the striping rule needs to know about each pane of a page, in order.
  getStripeInputs(pageId) {
    const allNodes = this.allNodes.get();
    const page = allNodes.get(pageId);
    if (!page || page.nodeType !== "StoryFragment") return [];
    return (page.paneIds || []).map((id) => {
      const pane = allNodes.get(id);
      const breakNode = this.getChildNodeIDs(id).map((childId) => allNodes.get(childId)).find(
        (child) => child?.nodeType === "BgPane" && child.type === "visual-break"
      );
      const input = { id };
      if (pane?.bgColour) input.ownColour = pane.bgColour;
      if (breakNode) {
        input.isBreak = true;
        input.breakVariant = breakNode.breakDesktop?.image || breakNode.breakTablet?.image || breakNode.breakMobile?.image || "";
      }
      return input;
    });
  }
  // What striping gives a pane: nothing when its page is not striped, or it
  // is on no page.
  getPaneStripe(paneId) {
    const page = this.pageOfPane(paneId);
    if (!page) return void 0;
    const pair = parseStriping(page.meta?.[STRIPING_META_KEY]);
    if (!pair) return void 0;
    return computeStriping(this.getStripeInputs(page.id), pair)[paneId];
  }
  // The text colours used in a pane: every textCOLOR of its class maps, on
  // any tag, node or viewport, as stored (a Tailwind colour name or a hex).
  getPaneTextColours(paneId) {
    const allNodes = this.allNodes.get();
    const found = /* @__PURE__ */ new Set();
    const collect = (viewports) => {
      if (!viewports || typeof viewports !== "object") return;
      Object.values(viewports).forEach((classes) => {
        const colour = classes?.textCOLOR;
        if (typeof colour === "string" && colour) found.add(colour);
      });
    };
    for (const id of this.paneSubtreeIds(paneId)) {
      const node = allNodes.get(id);
      if (!node) continue;
      if (node.defaultClasses) {
        Object.values(node.defaultClasses).forEach(collect);
      }
      collect(node.overrideClasses);
    }
    return [...found];
  }
  // The panes of a page that have a colour of their own: a stored bgColour,
  // or for a break a stored shape colour.
  getPanesWithOwnColour(pageId) {
    const allNodes = this.allNodes.get();
    const page = allNodes.get(pageId);
    if (!page || page.nodeType !== "StoryFragment") return [];
    return (page.paneIds || []).filter((id) => {
      const pane = allNodes.get(id);
      if (pane?.bgColour) return true;
      return this.getChildNodeIDs(id).some((childId) => {
        const child = allNodes.get(childId);
        return child?.nodeType === "BgPane" && child.type === "visual-break" && !!(child.breakDesktop?.svgFill || child.breakTablet?.svgFill || child.breakMobile?.svgFill);
      });
    });
  }
  // Reset pane colours: removes the own colour of the given panes (and the
  // stored colours of those that are breaks), so each shows what its page
  // gives it. One undo step.
  resetPaneColours(paneIds) {
    const allNodes = this.allNodes.get();
    const changed = [];
    for (const id of new Set(paneIds)) {
      const pane = allNodes.get(id);
      if (!pane || pane.nodeType !== "Pane") continue;
      const cleared = cloneDeep(pane);
      delete cleared.bgColour;
      changed.push(cleared);
      for (const childId of this.getChildNodeIDs(id)) {
        const child = allNodes.get(childId);
        if (child?.nodeType !== "BgPane" || child.type !== "visual-break") {
          continue;
        }
        const clearedBreak = cloneDeep(child);
        if (clearedBreak.breakDesktop) clearedBreak.breakDesktop.svgFill = "";
        if (clearedBreak.breakTablet) clearedBreak.breakTablet.svgFill = "";
        if (clearedBreak.breakMobile) clearedBreak.breakMobile.svgFill = "";
        changed.push(clearedBreak);
      }
    }
    if (changed.length > 0) this.modifyNodes(changed);
  }
  // Whether a page is striped.
  isPageStriped(pageId) {
    const page = this.allNodes.get().get(pageId);
    return !!page && !!parseStriping(page.meta?.[STRIPING_META_KEY]);
  }
  getPanelMode(nodeId, panel) {
    const activeMode = this.activePaneMode.get();
    if (activeMode.panel === panel && activeMode.paneId === nodeId) {
      return activeMode.mode;
    }
    return "";
  }
  setPanelMode(nodeId, panel, mode) {
    this.closeAllPanelsExcept(nodeId, panel);
    this.activePaneMode.set({
      paneId: nodeId,
      panel,
      mode
    });
  }
  getPaneAddMode(nodeId) {
    const mode = this.getPanelMode(nodeId, "add");
    return mode ? mode : "DEFAULT" /* DEFAULT */;
  }
  setPaneAddMode(nodeId, mode) {
    this.setPanelMode(nodeId, "add", mode);
  }
  getContextPaneMode(nodeId) {
    const mode = this.getPanelMode(nodeId, "context");
    return mode ? mode : "DEFAULT" /* DEFAULT */;
  }
  setContextPaneMode(nodeId, mode) {
    this.setPanelMode(nodeId, "context", mode);
  }
  getStoryFragmentMode(nodeId) {
    const mode = this.getPanelMode(nodeId, "storyfragment");
    return mode ? mode : "DEFAULT" /* DEFAULT */;
  }
  setStoryFragmentMode(nodeId, mode) {
    this.setPanelMode(nodeId, "storyfragment", mode);
  }
  closeAllPanels() {
    this.activePaneMode.set({
      paneId: "",
      panel: "",
      mode: ""
    });
  }
  closeAllPanelsExcept(nodeId, panel) {
    if (panel === "styles-memory") {
      return;
    }
    const currentPanel = this.activePaneMode.get();
    if (currentPanel.paneId !== nodeId || currentPanel.panel !== panel) {
      settingsPanelStore.set(null);
    }
  }
  ogImageParamsStore = map({});
  getOgImageParams(nodeId) {
    const params = this.ogImageParamsStore.get()[nodeId];
    return params || {
      textColor: "#fcfcfc",
      bgColor: "#10120d",
      fontSize: void 0
    };
  }
  setOgImageParams(nodeId, params) {
    const currentParams = this.getOgImageParams(nodeId);
    this.ogImageParamsStore.setKey(nodeId, {
      ...currentParams,
      ...params
    });
  }
  updateHasPanesStatus() {
    const allNodes = this.allNodes.get();
    const storyFragments = Array.from(allNodes.values()).filter(
      (node) => node.nodeType === "StoryFragment"
    );
    const hasPanes = storyFragments.some(
      (node) => "paneIds" in node && node.paneIds.length > 0
    );
    this.hasPanes.set(hasPanes);
  }
  // Clears the changed flag of the given nodes in one new map: no history, no notify.
  // The save calls it once the whole save has succeeded.
  cleanNodes(nodeIds) {
    const current = this.allNodes.get();
    const newNodes = new Map(current);
    for (const nodeId of nodeIds) {
      const node = current.get(nodeId);
      if (!node || !node.isChanged) continue;
      const cleanedNode = { ...node };
      delete cleanedNode.isChanged;
      if (cleanedNode.nodeType === "StoryFragment") {
        delete cleanedNode.metaChanged;
      }
      newNodes.set(nodeId, cleanedNode);
    }
    this.allNodes.set(newNodes);
  }
  getDirtyNodes() {
    const allNodes = Array.from(this.allNodes.get().values());
    return allNodes.filter(
      (node) => "isChanged" in node && node.isChanged === true
    );
  }
  clearUndoHistory() {
    this.history.clearHistory();
  }
  // The ids of a pane and of every node below it, following the child lists.
  paneSubtreeIds(paneId) {
    const parentNodes = this.parentNodes.get();
    const ids = /* @__PURE__ */ new Set();
    const queue = [paneId];
    while (queue.length > 0) {
      const id = queue.shift();
      if (ids.has(id)) continue;
      ids.add(id);
      queue.push(...parentNodes.get(id) || []);
    }
    return [...ids];
  }
  // Deep copy of a pane for a history patch: taken before an action, handed
  // back to restorePane by its undo.
  snapshotPane(paneId) {
    const allNodes = this.allNodes.get();
    const parentNodes = this.parentNodes.get();
    const nodes = [];
    const children = [];
    for (const id of this.paneSubtreeIds(paneId)) {
      const node = allNodes.get(id);
      if (node) nodes.push(node);
      const list = parentNodes.get(id);
      if (list) children.push([id, list]);
    }
    return cloneDeep({ paneId, nodes, children });
  }
  // Puts a pane back as the snapshot holds it: removes what is below the pane
  // now (nodes the action made included) and installs fresh copies, so the
  // stored snapshot never becomes live and can be restored again.
  restorePane(snapshot) {
    const fresh = cloneDeep(snapshot);
    const allNodes = new Map(this.allNodes.get());
    const parentNodes = new Map(this.parentNodes.get());
    const removed = new Set(this.paneSubtreeIds(snapshot.paneId));
    for (const id of removed) {
      allNodes.delete(id);
      parentNodes.delete(id);
    }
    for (const node of fresh.nodes) {
      allNodes.set(node.id, node);
    }
    for (const [id, list] of fresh.children) {
      parentNodes.set(id, list);
    }
    this.allNodes.set(allNodes);
    this.parentNodes.set(parentNodes);
  }
  // Runs a change to one pane (its settings, or anything below it) as one
  // undo step that marks the pane changed. The change itself records nothing:
  // the step holds the pane before and after it, so undo and redo put back
  // the same nodes with the same ids.
  changePane(paneId, change) {
    const before = this.snapshotPane(paneId);
    change();
    this.touchPanes([paneId]);
    if (this.isTemplate.get()) return;
    const after = this.snapshotPane(paneId);
    const replay = (ctx, snapshot) => {
      ctx.restorePane(snapshot);
      ctx.touchPanes([paneId]);
    };
    if (VERBOSE) console.log("[Nodes] Action: changePane", { paneId });
    this.history.addPatch({
      op: 2 /* REPLACE */,
      undo: (ctx) => replay(ctx, before),
      redo: (ctx) => replay(ctx, after)
    });
  }
  getChildNodeIDs(parentNodeId) {
    const returnVal = this.parentNodes.get()?.get(parentNodeId) || [];
    return returnVal;
  }
  setClickedParentLayer(layer) {
    this.clickedParentLayer.set(layer);
  }
  handleEraseEvent(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (!node) return;
    switch (node.nodeType) {
      case `Pane`: {
        const storyfragmentNodeId = this.getClosestNodeTypeFromId(
          nodeId,
          "StoryFragment"
        );
        const storyfragmentNode = cloneDeep(
          this.allNodes.get().get(storyfragmentNodeId)
        );
        this.modifyNodes([{ ...storyfragmentNode }]);
        break;
      }
      case `TagElement`: {
        const paneNodeId = this.getClosestNodeTypeFromId(nodeId, "Pane");
        const paneNode = cloneDeep(
          this.allNodes.get().get(paneNodeId)
        );
        this.modifyNodes([{ ...paneNode }]);
        break;
      }
      default:
    }
  }
  handleClickEvent(dblClick = false) {
    const toolModeVal = this.toolModeValStore.get().value;
    const node = this.allNodes.get().get(this.clickedNodeId.get());
    if (!node) return;
    switch (toolModeVal) {
      case `text`:
        if (dblClick && node.nodeType === "TagElement" && "tagName" in node && (node.tagName === "a" || node.tagName === "button")) {
          handleClickEventDefault(
            node,
            dblClick,
            this.clickedParentLayer.get()
          );
        }
        if (dblClick && ![`Markdown`].includes(node.nodeType)) {
          handleClickEventDefault(
            node,
            dblClick,
            this.clickedParentLayer.get()
          );
        }
        break;
      default:
    }
    this.setClickedParentLayer(null);
  }
  // Wraps the selected words in a link. Resolves with the link's id, or null
  // when the selection cannot be wrapped (nothing changes then).
  async wrapRangeInAnchor(range) {
    const wrapper = {
      id: `a-${ulid()}`,
      nodeType: "TagElement",
      parentId: range.lcaNodeId,
      tagName: "a",
      href: "#",
      overrideClasses: {}
    };
    return this.wrapRange(range, () => wrapper);
  }
  /**
   * Wraps the nodes of a word selection in a new element, as one undo step.
   * The splits and the wrap are computed on copies of the maps and written
   * only when every part succeeded: a selection that cannot be wrapped
   * changes nothing and records nothing. Ids are made once, so a redo puts
   * back the same nodes.
   */
  wrapRange(range, makeWrapper) {
    const { startNodeId, endNodeId, lcaNodeId, blockNodeId } = range;
    if (!startNodeId || !endNodeId || !lcaNodeId || !blockNodeId) {
      return Promise.resolve(null);
    }
    const allNodes = new Map(this.allNodes.get());
    const parentNodes = new Map(this.parentNodes.get());
    let firstId;
    let lastId;
    if (startNodeId === endNodeId) {
      const head = this._splitTextNode(
        allNodes,
        parentNodes,
        endNodeId,
        range.endCharOffset
      ).left;
      firstId = head ? this._splitTextNode(
        allNodes,
        parentNodes,
        head,
        range.startCharOffset
      ).right : null;
      lastId = firstId;
    } else {
      lastId = this._splitTextNode(
        allNodes,
        parentNodes,
        endNodeId,
        range.endCharOffset
      ).left;
      firstId = this._splitTextNode(
        allNodes,
        parentNodes,
        startNodeId,
        range.startCharOffset
      ).right;
    }
    const siblings = parentNodes.get(lcaNodeId) || [];
    const firstIndex = firstId ? siblings.indexOf(firstId) : -1;
    const lastIndex = lastId ? siblings.indexOf(lastId) : -1;
    if (firstIndex === -1 || lastIndex < firstIndex) {
      return Promise.resolve(null);
    }
    const wrappedIds = siblings.slice(firstIndex, lastIndex + 1);
    const wrapped = wrappedIds.map((id) => allNodes.get(id));
    const wrapper = makeWrapper(wrapped);
    allNodes.set(wrapper.id, wrapper);
    for (const node of wrapped) {
      allNodes.set(node.id, { ...node, parentId: wrapper.id });
    }
    parentNodes.set(wrapper.id, wrappedIds);
    parentNodes.set(lcaNodeId, [
      ...siblings.slice(0, firstIndex),
      wrapper.id,
      ...siblings.slice(lastIndex + 1)
    ]);
    this.changePane(this.getClosestNodeTypeFromId(blockNodeId, "Pane"), () => {
      this.allNodes.set(allNodes);
      this.parentNodes.set(parentNodes);
    });
    return new Promise((resolve) => setTimeout(() => resolve(wrapper.id), 310));
  }
  applyShellToPane(paneId, template) {
    const allNodesMap = this.allNodes.get();
    const originalPane = allNodesMap.get(paneId);
    if (!originalPane) return;
    const nodesToUpdate = [];
    const paneNode = cloneDeep(originalPane);
    if (template.bgColour) {
      paneNode.bgColour = template.bgColour;
    }
    if (template.htmlAst) {
      paneNode.htmlAst = template.htmlAst;
    }
    nodesToUpdate.push(paneNode);
    const childrenIds = this.getChildNodeIDs(paneId);
    const gridNodeRaw = childrenIds.map((id) => allNodesMap.get(id)).find((n) => n?.nodeType === "GridLayoutNode");
    if (gridNodeRaw && template.gridLayout) {
      const gridLayoutNode = cloneDeep(gridNodeRaw);
      if (template.gridLayout.parentClasses) {
        gridLayoutNode.parentClasses = template.gridLayout.parentClasses;
      }
      if (template.gridLayout.defaultClasses) {
        gridLayoutNode.defaultClasses = template.gridLayout.defaultClasses;
      }
      nodesToUpdate.push(gridLayoutNode);
      if (template.gridLayout.nodes && Array.isArray(template.gridLayout.nodes)) {
        const columnIds = this.getChildNodeIDs(gridLayoutNode.id);
        columnIds.forEach((colId, index) => {
          const templateCol = template.gridLayout.nodes[index];
          const colNodeRaw = allNodesMap.get(colId);
          if (templateCol && colNodeRaw) {
            const liveColNode = cloneDeep(
              colNodeRaw
            );
            liveColNode.gridClasses = templateCol.gridClasses;
            nodesToUpdate.push(liveColNode);
          }
        });
      }
    } else {
      const markdownNodes = childrenIds.map((id) => allNodesMap.get(id)).filter(
        (n) => n?.nodeType === "Markdown"
      );
      if (markdownNodes.length > 0 && template.markdown) {
        const primaryMarkdown = cloneDeep(markdownNodes[0]);
        if (template.markdown.parentClasses) {
          primaryMarkdown.parentClasses = template.markdown.parentClasses;
        }
        if (template.markdown.defaultClasses) {
          primaryMarkdown.defaultClasses = template.markdown.defaultClasses;
        }
        nodesToUpdate.push(primaryMarkdown);
      }
    }
    this.modifyNodes(nodesToUpdate, { merge: false });
  }
  // The running creative-pane asset edit of each pane. A pane takes one at a
  // time, each from the pane the one before it left, so an edit whose compile
  // answers late cannot overwrite a newer one.
  creativeAssetEdits = /* @__PURE__ */ new Map();
  /**
   * Changes an image, link or button of a creative pane and recompiles its CSS.
   * Rejects when the compile fails; the pane is then left as it was.
   */
  updateCreativeAsset(paneId, astId, updates) {
    const previous = this.creativeAssetEdits.get(paneId) ?? Promise.resolve();
    const edit = previous.catch(() => {
    }).then(() => this.applyCreativeAsset(paneId, astId, updates));
    this.creativeAssetEdits.set(paneId, edit);
    const forget = () => {
      if (this.creativeAssetEdits.get(paneId) === edit)
        this.creativeAssetEdits.delete(paneId);
    };
    edit.then(forget, forget);
    return edit;
  }
  async applyCreativeAsset(paneId, astId, updates) {
    for (; ; ) {
      const originalPane = this.allNodes.get().get(paneId);
      if (!originalPane || originalPane.nodeType !== "Pane") return;
      const basePayload = originalPane.htmlAst;
      if (!basePayload) return;
      if (updates.tagName === "a" && updates.buttonPayload?.callbackPayload) {
        try {
          const config = window.TRACTSTACK_CONFIG || {};
          const lexed = lispLexer(updates.buttonPayload.callbackPayload);
          const resolvedHref = preParseAction(
            lexed,
            originalPane.slug,
            !!originalPane.isContextPane,
            config
          );
          if (resolvedHref) {
            updates.href = resolvedHref;
          }
        } catch (e) {
          console.warn("[Nodes] Failed to resolve href from ActionLisp:", e);
        }
      }
      const newHtmlAst = await regenerateCreativePane(
        basePayload,
        astId,
        updates
      );
      const currentPane = this.allNodes.get().get(paneId);
      if (currentPane?.htmlAst !== basePayload) continue;
      const paneNode = cloneDeep(currentPane);
      paneNode.htmlAst = newHtmlAst;
      this.modifyNodes([paneNode]);
      return;
    }
  }
  updateCreativePane(paneId, containerId, htmlContent) {
    const originalPane = this.allNodes.get().get(paneId);
    if (!originalPane || originalPane.nodeType !== "Pane") return;
    const paneNode = cloneDeep(originalPane);
    if (!("htmlAst" in paneNode) || !paneNode.htmlAst) return;
    const newChildren = rehydrateChildrenFromHtml(htmlContent);
    const patchNode = (nodes) => {
      for (const node of nodes) {
        if (node.id === containerId) {
          node.children = newChildren;
          return true;
        }
        if (node.children && node.children.length > 0) {
          if (patchNode(node.children)) return true;
        }
      }
      return false;
    };
    if (patchNode(paneNode.htmlAst.tree)) {
      this.modifyNodes([paneNode], { merge: false });
    }
  }
  /**
   * Splits a text node in two at a character offset, in the given maps
   * (copies the caller owns; nothing live is touched). The left part keeps
   * the node's id and the right part is a new node after it. At offset 0 the
   * whole node is the right part and at its end the whole node is the left
   * part: no empty text node is made. A node that is not text gives neither.
   */
  _splitTextNode(allNodes, parentNodes, nodeId, offset) {
    const node = allNodes.get(nodeId);
    if (!node || node.tagName !== "text" || typeof node.copy !== "string") {
      return { left: null, right: null };
    }
    if (offset <= 0) return { left: null, right: nodeId };
    if (offset >= node.copy.length) return { left: nodeId, right: null };
    const right = {
      id: ulid(),
      nodeType: "TagElement",
      parentId: node.parentId,
      tagName: "text",
      copy: node.copy.substring(offset)
    };
    allNodes.set(nodeId, {
      ...node,
      copy: node.copy.substring(0, offset)
    });
    allNodes.set(right.id, right);
    const siblings = parentNodes.get(node.parentId) || [];
    parentNodes.set(
      node.parentId,
      insertAt(siblings, right.id, siblings.indexOf(nodeId) + 1)
    );
    return { left: nodeId, right: right.id };
  }
  /**
   * Wraps the selected words in a new formatting element, as one undo step.
   *
   * @param range - The selection range state.
   * @param tagName - The tag name for the wrapper element (e.g., 'span').
   * @param options - wordCarousel: the span is made as a Word Carousel of the
   *   wrapped text, in the same history step.
   * @returns A Promise that resolves with the new wrapper node's ID, or null.
   */
  async wrapRangeInSpan(range, tagName, options) {
    const wrapperId = ulid();
    return this.wrapRange(range, (wrapped) => {
      const wrapper = {
        id: wrapperId,
        nodeType: "TagElement",
        parentId: range.lcaNodeId,
        tagName
      };
      if (options?.wordCarousel) {
        const initialText = wrapped.map((node) => node.copy || "").join("");
        wrapper.wordCarouselPayload = {
          words: initialText ? [initialText] : [],
          speed: 2
        };
      }
      return wrapper;
    });
  }
  clickTimer = null;
  DOUBLE_CLICK_DELAY = 300;
  isProcessingDoubleClick = false;
  lastProcessedTime = 0;
  setClickedNodeId(nodeId, dblClick = false) {
    const now = Date.now();
    if (now - this.lastProcessedTime < 50 || this.isProcessingDoubleClick)
      return;
    let node = this.allNodes.get().get(nodeId);
    if (node && "tagName" in node) {
      while (node.parentId !== null && blockedClickNodes.has(node.tagName)) {
        node = this.allNodes.get().get(node.parentId);
      }
      if (!node) return;
    }
    if (dblClick) {
      if (this.clickTimer) {
        window.clearTimeout(this.clickTimer);
        this.clickTimer = null;
      }
      this.isProcessingDoubleClick = true;
      this.clickedNodeId.set(node.id);
      this.lastProcessedTime = now;
      window.setTimeout(() => {
        this.isProcessingDoubleClick = false;
      }, 100);
      this.handleClickEvent(true);
      return;
    }
    if (this.clickTimer) {
      window.clearTimeout(this.clickTimer);
    }
    this.clickTimer = window.setTimeout(() => {
      if (!this.isProcessingDoubleClick) {
        this.clickTimer = null;
        this.clickedNodeId.set(node.id);
        this.lastProcessedTime = Date.now();
        this.handleClickEvent(false);
      }
    }, this.DOUBLE_CLICK_DELAY);
  }
  // New empty containers, never .clear(): a save still running, or a history
  // patch, may hold the old ones.
  clearAll() {
    this.allNodes.set(/* @__PURE__ */ new Map());
    this.parentNodes.set(/* @__PURE__ */ new Map());
    this.rootNodeId.set("");
    this.notifications.clear();
  }
  buildNodesTreeFromRowDataMadeNodes(nodes) {
    if (nodes !== null) {
      this.clearAll();
      this.history.clearHistory();
      this.editingNodeId.set(null);
      this.clickedNodeId.set("");
      this.clickedParentLayer.set(null);
      this.ghostTextActiveId.set("");
      this.hasTitle.set(false);
      pendingHomePageIdStore.set(null);
      if (nodes?.menuNodes) this.addNodes(nodes.menuNodes);
      if (nodes?.tractstackNodes) this.addNodes(nodes.tractstackNodes);
      if (nodes?.paneNodes) this.addNodes(nodes.paneNodes);
      if (nodes?.childNodes) this.addNodes(nodes.childNodes);
      if (nodes?.storyfragmentNodes) this.addNodes(nodes.storyfragmentNodes);
      this.dropForeignChildEntries();
      this.updateHasPanesStatus();
    }
  }
  // A node stored under two parents (a block saved in two panes) has one copy
  // here, the last one loaded. It stays only in the list of the parent that
  // copy names; the other pane drops it at its next save.
  dropForeignChildEntries() {
    const allNodes = this.allNodes.get();
    let healed = null;
    for (const [parentId, children] of this.parentNodes.get()) {
      const kept = children.filter((id) => {
        const node = allNodes.get(id);
        if (!node || node.parentId === parentId) return true;
        console.warn(
          `[Nodes] ${id} is stored in pane ${this.paneOf(parentId)} and in pane ${this.paneOf(node.parentId || "")}; the editor keeps it in the second.`
        );
        return false;
      });
      if (kept.length !== children.length) {
        healed ??= new Map(this.parentNodes.get());
        healed.set(parentId, kept);
      }
    }
    if (healed) this.parentNodes.set(healed);
  }
  // The pane a node belongs to; the node itself when it is a pane.
  paneOf(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (node?.nodeType === "Pane") return nodeId;
    return this.getClosestNodeTypeFromId(nodeId, "Pane");
  }
  // Marks the panes changed without recording (that is what makes Save
  // appear) and re-renders them. Moves and deletes call it forward, in undo
  // and in redo, so a pane an undo touched is saved again.
  touchPanes(paneIds) {
    for (const paneId of new Set(paneIds)) {
      const paneNode = this.allNodes.get().get(paneId);
      if (!paneNode || paneNode.nodeType !== "Pane") continue;
      if (!paneNode.isChanged) {
        this.modifyNodes([{ ...paneNode }], {
          notify: false,
          recordHistory: false
        });
      }
      this.notifyNode(paneId);
    }
  }
  linkChildToParent(nodeId, parentId, specificIndex = -1) {
    const parentNodes = new Map(this.parentNodes.get());
    const children = parentNodes.get(parentId) || [];
    parentNodes.set(
      parentId,
      insertAt(
        children,
        nodeId,
        specificIndex === -1 ? children.length : specificIndex
      )
    );
    this.parentNodes.set(parentNodes);
  }
  addNode(data) {
    this.addNodes([data]);
  }
  // Adds the nodes through one new Map per store and a new array per child
  // list it touches: nothing that was live is changed in place. A list never
  // holds an id twice: an id that comes again takes the last place, where the
  // backend renders a repeated id.
  addNodes(nodes) {
    if (nodes.length === 0) return;
    const allNodes = new Map(this.allNodes.get());
    const parentNodes = new Map(this.parentNodes.get());
    const ownLists = /* @__PURE__ */ new Set();
    const link = (nodeId, parentId) => {
      if (ownLists.has(parentId)) {
        const children = parentNodes.get(parentId);
        const at = children.indexOf(nodeId);
        if (at !== -1) children.splice(at, 1);
        children.push(nodeId);
      } else {
        parentNodes.set(parentId, [
          ...removeFromArray(parentNodes.get(parentId) || [], nodeId),
          nodeId
        ]);
        ownLists.add(parentId);
      }
    };
    for (const data of nodes) {
      allNodes.set(data.id, data);
      if (data.parentId === null) {
        if (this.rootNodeId.get().length === 0) this.rootNodeId.set(data.id);
        continue;
      }
      if (data.nodeType === "StoryFragment") {
        const storyFragment = data;
        link(data.id, data.parentId);
        storyFragment.paneIds.forEach((paneId) => {
          const pane = allNodes.get(paneId);
          if (pane && pane.parentId !== data.id) {
            allNodes.set(paneId, { ...pane, parentId: data.id });
          }
          link(paneId, data.id);
        });
      } else if (data.nodeType !== "Pane") {
        link(data.id, data.parentId);
      }
    }
    this.allNodes.set(allNodes);
    this.parentNodes.set(parentNodes);
    this.updateHasPanesStatus();
  }
  allowInsert(nodeId, tagNameStr) {
    const node = this.allNodes.get().get(nodeId);
    if (!isDefined(node) || !hasTagName(node)) {
      return { allowInsertBefore: false, allowInsertAfter: false };
    }
    const markdownId = this.getClosestNodeTypeFromId(nodeId, "Markdown");
    const tagNameIds = this.getChildNodeIDs(markdownId);
    const tagNames = tagNameIds.map((id) => {
      const name = this.getNodeTagName(id);
      return toTag(name);
    }).filter((name) => name !== null);
    const offset = tagNameIds.indexOf(nodeId);
    const tagName = toTag(tagNameStr);
    if (!tagName || !isValidTag(node.tagName)) {
      return { allowInsertBefore: false, allowInsertAfter: false };
    }
    const allowInsertBefore = offset > -1 ? allowInsert_default(
      node,
      node.tagName,
      tagName,
      offset ? tagNames[offset - 1] : void 0
    ) : allowInsert_default(node, node.tagName, tagName);
    const allowInsertAfter = tagNames.length > offset ? allowInsert_default(node, node.tagName, tagName, tagNames[offset + 1]) : allowInsert_default(node, node.tagName, tagName);
    return { allowInsertBefore, allowInsertAfter };
  }
  allowInsertLi(nodeId, tagNameStr) {
    const node = this.allNodes.get().get(nodeId);
    if (!isDefined(node) || !hasTagName(node) || !node.parentId) {
      return { allowInsertBefore: false, allowInsertAfter: false };
    }
    const tagNameIds = this.getChildNodeIDs(node.parentId);
    const tagNames = tagNameIds.map((id) => {
      const name = this.getNodeTagName(id);
      return toTag(name);
    }).filter((name) => name !== null);
    const offset = tagNameIds.indexOf(nodeId);
    const tagName = toTag(tagNameStr);
    if (!tagName || !isValidTag(node.tagName)) {
      return { allowInsertBefore: false, allowInsertAfter: false };
    }
    const allowInsertBefore = offset > 0 ? allowInsert_default(node, node.tagName, tagName, tagNames[offset - 1]) : allowInsert_default(node, node.tagName, tagName);
    const allowInsertAfter = tagNames.length < offset ? allowInsert_default(node, node.tagName, tagName, tagNames[offset + 1]) : allowInsert_default(node, node.tagName, tagName);
    return { allowInsertBefore, allowInsertAfter };
  }
  getClosestNodeTypeFromId(startNodeId, nodeType) {
    const node = this.allNodes.get().get(startNodeId);
    if (!node || node.nodeType === "Root") return "";
    const parentId = node.parentId || "";
    const parentNode = this.allNodes.get().get(parentId);
    if (parentNode && parentNode.nodeType === nodeType) {
      return parentId;
    } else {
      return this.getClosestNodeTypeFromId(parentId, nodeType);
    }
  }
  getChildNodeByTagNames(startNodeId, tagNames) {
    const node = this.allNodes.get().get(startNodeId);
    if (!node || node.nodeType === "Root") return "";
    let firstChildId = "";
    if ("tagName" in node && tagNames.includes(node.tagName)) {
      firstChildId = node.id;
      return firstChildId;
    }
    this.getChildNodeIDs(node.id).forEach((childId) => {
      const foundId = this.getChildNodeByTagNames(childId, tagNames);
      if (foundId.length > 0 && firstChildId.length === 0) {
        firstChildId = foundId;
      }
    });
    return firstChildId;
  }
  getParentNodeByTagNames(startNodeId, tagNames) {
    const node = this.allNodes.get().get(startNodeId);
    if (!node || node.nodeType === "Root") return "";
    const parentId = node.parentId || "";
    const parentNode = this.allNodes.get().get(parentId);
    if (parentNode && "tagName" in parentNode && tagNames.includes(parentNode.tagName)) {
      return parentId;
    } else {
      return this.getParentNodeByTagNames(parentId, tagNames);
    }
  }
  getNodeSlug(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (!node || !(`slug` in node) || typeof node.slug !== `string`) return "";
    return node.slug;
  }
  getNodeTagName(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (!node || !(`tagName` in node) || typeof node.tagName !== `string`)
      return "";
    return node.tagName;
  }
  getIsContextPane(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (!node || !(`isContextPane` in node)) return false;
    return !!node.isContextPane;
  }
  getMenuNodeById(id) {
    const node = this.allNodes.get().get(id);
    return node?.nodeType === "Menu" ? node : null;
  }
  getTractStackNodeById(id) {
    const node = this.allNodes.get().get(id);
    return node?.nodeType === "TractStack" ? node : null;
  }
  getStoryFragmentNodeBySlug(slug) {
    const nodes = Array.from(this.allNodes.get().values());
    return nodes.find(
      (node) => node.nodeType === "StoryFragment" && "slug" in node && node.slug === slug
    ) || null;
  }
  getContextPaneNodeBySlug(slug) {
    const nodes = Array.from(this.allNodes.get().values());
    return nodes.find(
      (node) => node.nodeType === "Pane" && "slug" in node && node.slug === slug && "isContextPane" in node && node.isContextPane === true
    ) || null;
  }
  getImpressionNodesForPanes(paneIds) {
    const nodes = Array.from(this.allNodes.get().values());
    return nodes.filter(
      (node) => node.nodeType === "Impression" && typeof node.parentId === `string` && paneIds.includes(node.parentId)
    );
  }
  getPaneSlug(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (!node || node.nodeType !== "Pane") {
      return null;
    }
    if (!("slug" in node) || typeof node.slug !== "string") {
      return null;
    }
    return node.slug;
  }
  getNodeCodeHookPayload(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    const target = node && "codeHookTarget" in node ? node.codeHookTarget : void 0;
    const payload = node && "codeHookPayload" in node ? node.codeHookPayload : void 0;
    if (target) {
      return {
        target,
        ...payload && { params: payload }
      };
    }
    return null;
  }
  getPaneIsDecorative(nodeId) {
    const paneNode = this.allNodes.get().get(nodeId);
    if (paneNode.nodeType !== "Pane") {
      return false;
    }
    if (paneNode.isDecorative) return true;
    return false;
  }
  getPaneBeliefs(nodeId) {
    const paneNode = this.allNodes.get().get(nodeId);
    if (paneNode.nodeType !== "Pane") {
      return null;
    }
    const beliefs = {
      heldBeliefs: {},
      withheldBeliefs: {}
    };
    let anyBeliefs = false;
    if ("heldBeliefs" in paneNode) {
      beliefs.heldBeliefs = paneNode.heldBeliefs;
      anyBeliefs = true;
    }
    if ("withheldBeliefs" in paneNode) {
      beliefs.withheldBeliefs = paneNode.withheldBeliefs;
      anyBeliefs = true;
    }
    return anyBeliefs ? beliefs : null;
  }
  getNodeClasses(nodeId, viewport, depth = 0) {
    const isPreview = this.rootNodeId.get() === `tmp`;
    const node = this.allNodes.get().get(nodeId);
    if (!node) return "";
    switch (node.nodeType) {
      case "GridLayoutNode": {
        const gridNode = node;
        if (gridNode.parentClasses) {
          const [all, mobile, tablet, desktop] = processClassesForViewports(
            gridNode.parentClasses[depth],
            {},
            // No override classes for GridLayout parent case
            1
          );
          if (isPreview) return desktop[0];
          switch (viewport) {
            case "desktop":
              return desktop[0];
            case "tablet":
              return tablet[0];
            case "mobile":
              return mobile[0];
            default:
              return all[0];
          }
        }
        break;
      }
      case "Markdown":
        {
          const markdownFragment = node;
          if (markdownFragment.parentClasses) {
            const [all, mobile, tablet, desktop] = processClassesForViewports(
              markdownFragment.parentClasses[depth],
              {},
              // No override classes for Markdown parent case
              1
            );
            if (isPreview) return desktop[0];
            switch (viewport) {
              case "desktop":
                return desktop[0];
              case "tablet":
                return tablet[0];
              case "mobile":
                return mobile[0];
              default:
                return all[0];
            }
          }
          if ("parentCss" in markdownFragment) {
            return markdownFragment.parentCss[depth];
          }
        }
        break;
      case "TagElement": {
        const getButtonClasses = (node2) => {
          return {
            mobile: strippedStyles(node2.buttonPayload?.buttonClasses || {}),
            tablet: {},
            desktop: {}
          };
        };
        const getHoverClasses = (node2) => {
          return {
            mobile: strippedStyles(
              node2.buttonPayload?.buttonHoverClasses || {}
            ),
            tablet: {},
            desktop: {}
          };
        };
        if (hasButtonPayload(node)) {
          const [classesPayload] = processClassesForViewports(
            getButtonClasses(node),
            {},
            1
          );
          const [classesHoverPayload] = processClassesForViewports(
            getHoverClasses(node),
            {},
            1
          );
          return `${classesPayload?.length ? classesPayload[0] : ``} ${classesHoverPayload?.length ? addHoverPrefix(classesHoverPayload[0]) : ``}`;
        }
        if ("tagName" in node && node.tagName === "span") {
          const spanNode = node;
          const [all2, mobile2, tablet2, desktop2] = processClassesForViewports(
            { mobile: {}, tablet: {}, desktop: {} },
            spanNode.overrideClasses || {},
            1
          );
          const getClassString = (classes) => classes && classes.length > 0 ? classes[0] : "";
          if (isPreview) return getClassString(desktop2);
          switch (viewport) {
            case "desktop":
              return getClassString(desktop2);
            case "tablet":
              return getClassString(tablet2);
            case "mobile":
              return getClassString(mobile2);
            default:
              return getClassString(all2);
          }
        }
        const markdownParentId = this.getClosestNodeTypeFromId(
          nodeId,
          "Markdown"
        );
        if (!markdownParentId) break;
        const markdownParentNode = this.allNodes.get().get(markdownParentId);
        if (!markdownParentNode) break;
        const tagNameStr = node.tagName;
        let styleSourceNode = markdownParentNode;
        let styles = styleSourceNode.defaultClasses?.[tagNameStr];
        if (!styles || Object.keys(styles.mobile).length === 0) {
          const grandparent = markdownParentNode.parentId ? this.allNodes.get().get(markdownParentNode.parentId) : null;
          if (grandparent && isGridLayoutNode(grandparent)) {
            styleSourceNode = grandparent;
            styles = styleSourceNode.defaultClasses?.[tagNameStr];
          }
        }
        const baseStyles = styles && styles.mobile ? styles : { mobile: {}, tablet: {}, desktop: {} };
        const [all, mobile, tablet, desktop] = processClassesForViewports(
          baseStyles,
          node?.overrideClasses || {},
          1
        );
        if (isPreview) return desktop[0];
        switch (viewport) {
          case "desktop":
            return desktop[0];
          case "tablet":
            return tablet[0];
          case "mobile":
            return mobile[0];
          default:
            return all[0];
        }
      }
      case "StoryFragment": {
        const storyFragment = node;
        return typeof storyFragment?.tailwindBgColour === `string` ? `bg-${storyFragment?.tailwindBgColour}` : ``;
      }
    }
    return "";
  }
  nodeToNotify(nodeId, nodeType) {
    switch (nodeType) {
      case `StoryFragment`:
        return `root`;
      case `Pane`:
        if (this.getIsContextPane(nodeId)) return `root`;
        return this.getClosestNodeTypeFromId(nodeId, "StoryFragment");
      case `TagElement`:
      case `BgPane`:
      case `Markdown`:
      case `Impression`:
        return this.getClosestNodeTypeFromId(nodeId, "Pane");
      case `Menu`:
        break;
      default:
        console.warn(`nodeToNotify missed on`, nodeType);
    }
  }
  modifyNodes(newData, options) {
    const undoList = [];
    const redoList = [];
    const shouldNotify = options?.notify ?? true;
    const shouldRecordHistory = (options?.recordHistory ?? true) && !this.isTemplate.get();
    for (const incomingNode of newData) {
      const node = { ...incomingNode, isChanged: true };
      const currentNodeData = this.allNodes.get().get(node.id);
      if (!currentNodeData) continue;
      if (isDeepEqual(currentNodeData, node)) continue;
      if (VERBOSE) {
        console.log(`[Nodes] Modifying ${node.nodeType} (${node.id})`, node);
      }
      const before = shouldRecordHistory ? cloneDeep(currentNodeData) : null;
      const after = shouldRecordHistory ? cloneDeep(node) : null;
      const newNodes = new Map(this.allNodes.get());
      newNodes.set(node.id, node);
      this.allNodes.set(newNodes);
      switch (node.nodeType) {
        case "GridLayoutNode":
        case "TagElement":
        case "BgPane":
        case "Markdown": {
          const nodesToDirty = [];
          const paneNodeId = this.getClosestNodeTypeFromId(node.id, "Pane");
          if (paneNodeId) {
            const paneNode = this.allNodes.get().get(paneNodeId);
            if (paneNode && !paneNode.isChanged) {
              nodesToDirty.push({ ...paneNode });
            }
          }
          if (node.parentId) {
            const parentNode = this.allNodes.get().get(node.parentId);
            if (parentNode && parentNode.nodeType === "GridLayoutNode" && !parentNode.isChanged) {
              if (!nodesToDirty.some((n) => n.id === parentNode.id)) {
                nodesToDirty.push({ ...parentNode });
              }
            }
          }
          if (nodesToDirty.length > 0) {
            this.modifyNodes(nodesToDirty, {
              notify: false,
              recordHistory: false
            });
          }
          break;
        }
      }
      if (before && after) {
        undoList.push((ctx) => {
          const newNodes2 = new Map(ctx.allNodes.get());
          newNodes2.set(node.id, cloneDeep(before));
          ctx.allNodes.set(newNodes2);
          if (shouldNotify) {
            ctx.notifyNode(node.id);
          }
        });
        redoList.push((ctx) => {
          const newNodes2 = new Map(ctx.allNodes.get());
          newNodes2.set(node.id, cloneDeep(after));
          ctx.allNodes.set(newNodes2);
          if (shouldNotify) {
            ctx.notifyNode(node.id);
          }
        });
      }
      if (shouldNotify) {
        this.notifyNode(node.id);
        const parentNodeToNotify = this.nodeToNotify(node.id, node.nodeType);
        if (parentNodeToNotify && parentNodeToNotify !== node.id) {
          this.notifyNode(parentNodeToNotify);
        } else this.notifyNode("root");
      }
    }
    if (undoList.length > 0) {
      this.history.addPatch(
        {
          op: 2 /* REPLACE */,
          undo: (ctx) => {
            undoList.forEach((fn) => fn(ctx));
          },
          redo: (ctx) => {
            redoList.forEach((fn) => fn(ctx));
          }
        },
        { merge: options?.merge }
      );
    }
  }
  getNodeStringStyles(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    return this.getStringBgColorStyle(node);
  }
  getNodeCSSPropertiesStyles(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    return this.getPaneBgColorStyle(node);
  }
  getPaneBgColorStyle(node) {
    if (!node) return {};
    switch (node?.nodeType) {
      case "Pane": {
        const pane = node;
        if (pane.bgColour) {
          return { backgroundColor: pane.bgColour };
        }
        const stripe = this.getPaneStripe(pane.id);
        if (stripe) {
          return { backgroundColor: stripe.background };
        }
        if ("bgColour" in pane) {
          return { backgroundColor: pane.bgColour };
        }
      }
    }
    return {};
  }
  getStringBgColorStyle(node) {
    if (!node) return "";
    switch (node?.nodeType) {
      case "Pane": {
        const pane = node;
        if (pane.bgColour) {
          return `background-color: ${pane.bgColour}`;
        }
        const stripe = this.getPaneStripe(pane.id);
        if (stripe) {
          return `background-color: ${stripe.background}`;
        }
        if ("bgColour" in pane) {
          return `background-color: ${pane.bgColour}`;
        }
      }
    }
    return "";
  }
  // A context page is one pane, so a template fills that pane instead of
  // adding another: everything below it is replaced and the page keeps its
  // own identity (id, title, slug, dates). One undo step.
  fillContextPane(owner, pane) {
    const ownerId = owner.id;
    const duplicatedPane = {
      ...cloneDeep(pane),
      id: ownerId,
      parentId: owner.parentId,
      title: owner.title,
      slug: owner.slug,
      created: owner.created,
      changed: owner.changed,
      isContextPane: true
    };
    if (pane.htmlAst) {
      duplicatedPane.htmlAst = pane.htmlAst;
    } else {
      delete duplicatedPane.htmlAst;
    }
    const allNodes = this._processPaneTemplate(
      duplicatedPane,
      ownerId
    );
    if (duplicatedPane.bgPane) {
      delete duplicatedPane.bgPane;
    }
    if (duplicatedPane.markdown) {
      delete duplicatedPane.markdown;
    }
    if (duplicatedPane.gridLayout) {
      delete duplicatedPane.gridLayout;
    }
    this.changePane(ownerId, () => {
      this.deleteChildren(ownerId);
      this.addNodes([duplicatedPane, ...allNodes]);
    });
    return ownerId;
  }
  addTemplatePane(ownerId, pane, insertPaneId, location, options) {
    const ownerNode = this.allNodes.get().get(ownerId);
    if (ownerNode && isContextPaneNode(ownerNode)) {
      return this.fillContextPane(ownerNode, pane);
    }
    if (ownerNode?.nodeType !== "StoryFragment" && ownerNode?.nodeType !== "Root" && ownerNode?.nodeType !== "File" && ownerNode?.nodeType !== "TractStack") {
      return;
    }
    const duplicatedPane = cloneDeep(pane);
    const duplicatedPaneId = pane?.id || ulid();
    duplicatedPane.id = duplicatedPaneId;
    duplicatedPane.parentId = ownerNode.id;
    if (!options?.keepColour && ownerNode.nodeType === "StoryFragment" && this.isPageStriped(ownerNode.id)) {
      delete duplicatedPane.bgColour;
      if (duplicatedPane.bgPane && duplicatedPane.bgPane.type === "visual-break") {
        const bgPane = duplicatedPane.bgPane;
        if (bgPane.breakDesktop) bgPane.breakDesktop.svgFill = "";
        if (bgPane.breakTablet) bgPane.breakTablet.svgFill = "";
        if (bgPane.breakMobile) bgPane.breakMobile.svgFill = "";
      }
    }
    if (this.rootNodeId.get() !== "tmp") {
      if (ownerNode.nodeType === "StoryFragment" && "slug" in ownerNode && "title" in ownerNode && typeof ownerNode.title === `string` && duplicatedPane.slug === "" && duplicatedPane.title === "") {
        duplicatedPane.slug = `${ownerNode.slug}-${duplicatedPaneId.slice(-4)}`;
        duplicatedPane.title = `${ownerNode.title.slice(0, 20)}-${duplicatedPaneId.slice(-4)}`;
      }
    }
    const allNodes = this._processPaneTemplate(
      duplicatedPane,
      duplicatedPaneId
    );
    if (duplicatedPane.bgPane) {
      delete duplicatedPane.bgPane;
    }
    if (duplicatedPane.markdown) {
      delete duplicatedPane.markdown;
    }
    if (duplicatedPane.gridLayout) {
      delete duplicatedPane.gridLayout;
    }
    const storyFragmentNode = ownerNode;
    let specificIdx = -1;
    let elIdx = -1;
    let insertedIntoPaneIds = false;
    let updatedFragment = null;
    if (insertPaneId && location && storyFragmentNode?.nodeType === "StoryFragment") {
      insertedIntoPaneIds = true;
      updatedFragment = cloneDeep(storyFragmentNode);
      specificIdx = updatedFragment.paneIds.indexOf(insertPaneId);
      elIdx = specificIdx;
      if (elIdx === -1) {
        updatedFragment.paneIds.push(duplicatedPane.id);
      } else {
        if (location === "before") {
          updatedFragment.paneIds.splice(elIdx, 0, duplicatedPane.id);
          specificIdx = Math.max(0, specificIdx - 1);
        } else {
          updatedFragment.paneIds.splice(elIdx + 1, 0, duplicatedPane.id);
          specificIdx = Math.min(
            specificIdx + 1,
            updatedFragment.paneIds.length
          );
        }
      }
    }
    duplicatedPane.isChanged = true;
    this.addNode(duplicatedPane);
    this.linkChildToParent(
      duplicatedPane.id,
      duplicatedPane.parentId,
      specificIdx
    );
    this.addNodes(allNodes);
    if (updatedFragment) {
      this.modifyNodes([updatedFragment], {
        notify: false,
        recordHistory: false
      });
    }
    this.notifyNode(ownerId);
    const nodesToHistory = [duplicatedPane, ...allNodes];
    if (!this.isTemplate.get()) {
      if (VERBOSE)
        console.log("[Nodes] Action: addTemplatePane", {
          id: duplicatedPane.id,
          slug: duplicatedPane.slug
        });
      this.history.addPatch({
        op: 0 /* ADD */,
        undo: (ctx) => {
          ctx.deleteNodes(nodesToHistory);
          const storyFragment = ctx.allNodes.get().get(ownerId);
          if (storyFragment?.nodeType === "StoryFragment" && Array.isArray(storyFragment.paneIds) && storyFragment.paneIds.includes(duplicatedPane.id)) {
            const updatedFragment2 = cloneDeep(storyFragment);
            updatedFragment2.paneIds = updatedFragment2.paneIds.filter(
              (id) => id !== duplicatedPane.id
            );
            ctx.modifyNodes([updatedFragment2], { recordHistory: false });
          }
        },
        redo: (ctx) => {
          ctx.addNodes(nodesToHistory);
          const storyFragment = ctx.allNodes.get().get(ownerId);
          if (insertedIntoPaneIds && storyFragment?.nodeType === "StoryFragment" && Array.isArray(storyFragment.paneIds) && !storyFragment.paneIds.includes(duplicatedPane.id)) {
            const updatedFragment2 = cloneDeep(storyFragment);
            if (elIdx === -1) {
              updatedFragment2.paneIds.push(duplicatedPane.id);
            } else if (location === "before") {
              updatedFragment2.paneIds.splice(elIdx, 0, duplicatedPane.id);
            } else {
              updatedFragment2.paneIds.splice(elIdx + 1, 0, duplicatedPane.id);
            }
            ctx.modifyNodes([updatedFragment2], { recordHistory: false });
          }
          ctx.linkChildToParent(
            duplicatedPane.id,
            duplicatedPane.parentId,
            specificIdx
          );
        }
      });
    }
    return duplicatedPaneId;
  }
  handleInsertSignal(tagName, nodeId) {
    switch (tagName) {
      case `a`:
        settingsPanelStore.set({
          action: `style-link`,
          nodeId,
          expanded: true
        });
        break;
      case `img`:
        settingsPanelStore.set({
          action: `style-image`,
          nodeId,
          expanded: true
        });
        break;
      case `code`:
        settingsPanelStore.set({
          action: `style-widget`,
          nodeId,
          expanded: true
        });
        break;
    }
    this.toolModeValStore.set({ value: "text" });
    this.notifyNode("root");
  }
  addTemplateImpressionNode(targetId, node) {
    const targetNode = this.allNodes.get().get(targetId);
    if (!targetNode || targetNode.nodeType !== "Pane") {
      return;
    }
    const duplicatedNodes = cloneDeep(node);
    const flattenedNodes = this.setupTemplateNodeRecursively(
      duplicatedNodes,
      targetId
    );
    this.addNodes(flattenedNodes);
    if (!this.isTemplate.get()) {
      if (VERBOSE)
        console.log("[Nodes] Action: addTemplateImpressionNode", {
          targetId,
          nodeCount: flattenedNodes.length
        });
      this.history.addPatch({
        op: 0 /* ADD */,
        undo: (ctx) => ctx.deleteNodes(flattenedNodes),
        redo: (ctx) => ctx.addNodes(flattenedNodes)
      });
    }
  }
  addTemplateNode(targetId, node, insertNodeId, location) {
    let targetNode = this.allNodes.get().get(targetId);
    if (!targetNode || targetNode.nodeType !== "Pane" && targetNode.nodeType !== "Markdown" && targetNode.nodeType !== "TagElement") {
      console.error("addTemplateNode received an invalid targetId.");
      return null;
    }
    let parentId = targetNode.nodeType === "Markdown" || targetNode.nodeType === "Pane" ? targetId : this.getClosestNodeTypeFromId(targetId, "Markdown");
    const paneNodeId = this.getClosestNodeTypeFromId(targetId, "Pane");
    const originalPaneNode = this.allNodes.get().get(paneNodeId) ? cloneDeep(this.allNodes.get().get(paneNodeId)) : null;
    let autoCreatedMarkdownNode = null;
    if (targetNode.nodeType === "Pane") {
      const newMarkdownNode = {
        id: ulid(),
        nodeType: "Markdown",
        parentId: targetId,
        type: "markdown",
        markdownId: ulid(),
        defaultClasses: {}
      };
      autoCreatedMarkdownNode = newMarkdownNode;
      this.addNode(newMarkdownNode);
      parentId = newMarkdownNode.id;
    }
    const duplicatedNodes = cloneDeep(node);
    let flattenedNodes = [];
    if (["img", "code"].includes(duplicatedNodes.tagName)) {
      const ulNode = {
        id: ulid(),
        nodeType: "TagElement",
        tagName: "ul",
        parentId
      };
      const liNode = {
        id: ulid(),
        nodeType: "TagElement",
        tagName: "li",
        tagNameCustom: duplicatedNodes.tagName,
        parentId: ulNode.id
      };
      duplicatedNodes.parentId = liNode.id;
      flattenedNodes = [
        ulNode,
        liNode,
        ...this.setupTemplateNodeRecursively(duplicatedNodes, liNode.id)
      ];
    } else {
      flattenedNodes = this.setupTemplateNodeRecursively(
        duplicatedNodes,
        parentId
      );
    }
    if (originalPaneNode) {
      this.modifyNodes([{ ...originalPaneNode }], {
        notify: false,
        recordHistory: false
      });
    }
    this.addNodes(flattenedNodes);
    const newTopLevelNodes = flattenedNodes.filter(
      (n) => n.parentId === parentId
    );
    const newTopLevelIds = newTopLevelNodes.map((n) => n.id);
    let referenceId = insertNodeId;
    while (referenceId) {
      const referenceNode = this.allNodes.get().get(referenceId);
      if (!referenceNode || referenceNode.parentId === parentId) break;
      referenceId = referenceNode.parentId || void 0;
    }
    const parentNodesMap = new Map(this.parentNodes.get());
    const parentChildren = parentNodesMap.get(parentId);
    if (referenceId && location && parentChildren) {
      const insertIndex = parentChildren.indexOf(referenceId);
      if (insertIndex !== -1) {
        const currentChildren = parentChildren.filter(
          (id) => !newTopLevelIds.includes(id)
        );
        if (location === "before") {
          currentChildren.splice(insertIndex, 0, ...newTopLevelIds);
        } else {
          currentChildren.splice(insertIndex + 1, 0, ...newTopLevelIds);
        }
        parentNodesMap.set(parentId, currentChildren);
        this.parentNodes.set(parentNodesMap);
      }
    }
    if (!this.isTemplate.get()) {
      if (VERBOSE)
        console.log("[Nodes] Action: addTemplateNode", {
          targetId,
          nodeCount: flattenedNodes.length
        });
      this.history.addPatch({
        op: 0 /* ADD */,
        undo: (ctx) => {
          ctx.deleteNodes(flattenedNodes);
          if (autoCreatedMarkdownNode) {
            ctx.deleteNodes([autoCreatedMarkdownNode]);
          }
          if (originalPaneNode) {
            const newNodes = new Map(ctx.allNodes.get());
            newNodes.set(originalPaneNode.id, originalPaneNode);
            ctx.allNodes.set(newNodes);
          }
          if (paneNodeId) ctx.notifyNode(paneNodeId);
        },
        redo: (ctx) => {
          if (originalPaneNode) {
            ctx.modifyNodes([{ ...originalPaneNode }], {
              notify: false,
              recordHistory: false
            });
          }
          if (autoCreatedMarkdownNode) {
            ctx.addNode(autoCreatedMarkdownNode);
          }
          ctx.addNodes(flattenedNodes);
          const parentNodesMap2 = new Map(ctx.parentNodes.get());
          const parentChildren2 = parentNodesMap2.get(parentId);
          if (referenceId && location && parentChildren2) {
            const insertIndex = parentChildren2.indexOf(referenceId);
            if (insertIndex !== -1) {
              const currentChildren = parentChildren2.filter(
                (id) => !newTopLevelIds.includes(id)
              );
              if (location === "before") {
                currentChildren.splice(insertIndex, 0, ...newTopLevelIds);
              } else {
                currentChildren.splice(insertIndex + 1, 0, ...newTopLevelIds);
              }
              parentNodesMap2.set(parentId, currentChildren);
              ctx.parentNodes.set(parentNodesMap2);
            }
          }
          if (paneNodeId) ctx.notifyNode(paneNodeId);
        }
      });
    }
    if (paneNodeId) {
      this.notifyNode(paneNodeId);
    }
    return flattenedNodes.length > 0 ? flattenedNodes[0].id : null;
  }
  setupTemplateNodeRecursively(node, parentId) {
    let result = [];
    if (!node) return result;
    node.id = ulid();
    node.parentId = parentId;
    const thisNode = cloneDeep(node);
    delete thisNode.nodes;
    result.push(thisNode);
    if ("nodes" in node && node.nodes) {
      for (let i = 0; i < node.nodes.length; ++i) {
        result = result.concat(
          this.setupTemplateNodeRecursively(node.nodes[i], node.id)
        );
      }
    }
    return result;
  }
  deleteChildren(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (!node) return [];
    const children = this.getNodesRecursively(node).reverse();
    children.shift();
    const deletedNodes = this.deleteNodes(children);
    this.notifyNode(node.id || "");
    return deletedNodes;
  }
  deleteNode(nodeId) {
    const originalNode = this.allNodes.get().get(nodeId);
    if (!originalNode) {
      return;
    }
    let targetNodeId = nodeId;
    let targetNode = originalNode;
    if (originalNode.nodeType === "TagElement" && "tagName" in originalNode && originalNode.tagName === "li" && originalNode.parentId) {
      const listNode = this.allNodes.get().get(originalNode.parentId);
      if (listNode && "tagName" in listNode && (listNode.tagName === "ul" || listNode.tagName === "ol")) {
        const listChildren = this.getChildNodeIDs(listNode.id);
        const isLastLi = listChildren.length === 1 && listChildren[0] === nodeId;
        if (isLastLi) {
          targetNodeId = listNode.id;
          targetNode = listNode;
        }
      }
    } else if (originalNode.nodeType === "TagElement" && "tagName" in originalNode && (originalNode.tagName === "img" || originalNode.tagName === "code")) {
      const liParentId = this.getParentNodeByTagNames(nodeId, ["li"]);
      if (liParentId) {
        const liNode = this.allNodes.get().get(liParentId);
        const liChildren = this.getChildNodeIDs(liParentId);
        const significantChildrenCount = liChildren.filter((childId) => {
          const child = this.allNodes.get().get(childId);
          if (!child) return false;
          if (child.tagName === "text" && (!child.copy || child.copy.trim() === "")) {
            return false;
          }
          return true;
        }).length;
        const isOnlySignificantChild = significantChildrenCount === 1;
        if (isOnlySignificantChild && liNode?.parentId) {
          const listNode = this.allNodes.get().get(liNode.parentId);
          if (listNode && "tagName" in listNode && (listNode.tagName === "ul" || listNode.tagName === "ol")) {
            const listChildren = this.getChildNodeIDs(listNode.id);
            const isLastLi = listChildren.length === 1 && listChildren[0] === liParentId;
            if (isLastLi) {
              targetNodeId = listNode.id;
              targetNode = listNode;
            } else {
              targetNodeId = liParentId;
              targetNode = liNode;
            }
          }
        }
      }
    }
    const parentId = targetNode.parentId;
    const toDelete = this.getNodesRecursively(targetNode).reverse();
    const closestMarkdownId = this.getClosestNodeTypeFromId(
      targetNode.id,
      "Markdown"
    );
    const siblingIdx = parentId !== null ? this.getChildNodeIDs(parentId).indexOf(targetNodeId) : -1;
    const elementPaneId = targetNode.nodeType === "TagElement" && parentId !== null ? this.getClosestNodeTypeFromId(closestMarkdownId, "Pane") : "";
    this.deleteNodes(toDelete);
    let paneIdx = -1;
    if (parentId !== null) {
      if (targetNode.nodeType === "Pane") {
        const storyFragment = this.allNodes.get().get(parentId);
        if (storyFragment) {
          paneIdx = storyFragment.paneIds.indexOf(targetNodeId);
          if (paneIdx !== -1) {
            this.modifyNodes(
              [
                {
                  ...storyFragment,
                  paneIds: removeFromArray(storyFragment.paneIds, targetNodeId)
                }
              ],
              { recordHistory: false }
            );
          }
        }
      } else if (elementPaneId) {
        this.touchPanes([elementPaneId]);
      }
    } else {
      if (targetNodeId === this.rootNodeId.get()) {
        this.rootNodeId.set("");
      }
    }
    this.notifyNode(ROOT_NODE_NAME);
    if (!this.isTemplate.get()) {
      if (VERBOSE)
        console.log("[Nodes] Action: deleteNode", {
          targetNodeId,
          deletedCount: toDelete.length
        });
      this.history.addPatch({
        op: 1 /* REMOVE */,
        undo: (ctx) => {
          ctx.addNodes(toDelete);
          if (parentId !== null && siblingIdx !== -1) {
            ctx.linkChildToParent(targetNodeId, parentId, siblingIdx);
          }
          if (targetNode.nodeType === "Pane" && parentId !== null) {
            const storyFragment = ctx.allNodes.get().get(parentId);
            if (storyFragment && paneIdx !== -1) {
              ctx.modifyNodes(
                [
                  {
                    ...storyFragment,
                    paneIds: insertAt(
                      storyFragment.paneIds,
                      targetNodeId,
                      paneIdx
                    )
                  }
                ],
                { recordHistory: false }
              );
            }
          }
          if (elementPaneId) ctx.touchPanes([elementPaneId]);
        },
        redo: (ctx) => {
          ctx.deleteNodes(toDelete);
          if (targetNode.nodeType === "Pane" && parentId !== null) {
            const storyFragment = ctx.allNodes.get().get(parentId);
            if (storyFragment && paneIdx !== -1) {
              ctx.modifyNodes(
                [
                  {
                    ...storyFragment,
                    paneIds: removeFromArray(
                      storyFragment.paneIds,
                      targetNodeId
                    )
                  }
                ],
                { recordHistory: false }
              );
            }
          }
          if (elementPaneId) ctx.touchPanes([elementPaneId]);
        }
      });
    }
  }
  getNodesRecursively(node) {
    let nodes = [];
    if (!node) return nodes;
    this.getChildNodeIDs(node.id).forEach((id) => {
      const collectedNodes = this.getNodesRecursively(
        this.allNodes.get().get(id)
      );
      nodes = collectedNodes.concat(nodes);
    });
    nodes.push(node);
    return nodes;
  }
  moveNode(nodeId, location) {
    const node = this.allNodes.get().get(nodeId);
    if (!node || node.nodeType === "Root") return;
    if (node.parentId) {
      const children = this.getChildNodeIDs(node.parentId);
      const idx = children.indexOf(nodeId);
      if (idx !== -1) {
        const newPosNodeId = children.at(
          location === "before" ? Math.max(idx - 1, 0) : Math.min(idx + 1, children.length - 1)
        );
        if (newPosNodeId) {
          this.moveNodeTo(nodeId, newPosNodeId, location);
        }
      }
    }
  }
  // The node a move concerns. An image or a widget stands for its list item,
  // and a list item that is alone in its list stands for the list, as
  // deleteNode treats them: a lone image and its list are one block.
  moveUnitId(nodeId) {
    const allNodes = this.allNodes.get();
    let node = allNodes.get(nodeId);
    if (!node || node.nodeType !== "TagElement") return nodeId;
    if (node.tagName === "img" || node.tagName === "code") {
      const parent = allNodes.get(node.parentId || "");
      if (parent?.nodeType === "TagElement" && parent.tagName === "li") {
        node = parent;
      }
    }
    if (node.tagName === "li") {
      const list = allNodes.get(node.parentId || "");
      if (list?.nodeType === "TagElement" && (list.tagName === "ul" || list.tagName === "ol") && this.getChildNodeIDs(list.id).length === 1) {
        node = list;
      }
    }
    return node.id;
  }
  // What a move unit is, by where it sits: a pane, a block (a direct child of
  // a Markdown), an item of a list, or a link or button inside text.
  moveKind(nodeId) {
    const allNodes = this.allNodes.get();
    const node = allNodes.get(nodeId);
    if (!node) return null;
    if (node.nodeType === "Pane") return "pane";
    if (node.nodeType !== "TagElement") return null;
    const parent = allNodes.get(node.parentId || "");
    if (!parent) return null;
    if (parent.nodeType === "Markdown") return "block";
    if (parent.nodeType !== "TagElement") return null;
    if (node.tagName === "li") {
      return parent.tagName === "ul" || parent.tagName === "ol" ? "item" : null;
    }
    if (node.tagName === "a" || node.tagName === "button") return "inline";
    return null;
  }
  // Whether the node may be put before or after the target: only next to its
  // own kind, and never next to itself or to anything inside itself. The drag
  // asks while hovering; moveNodeTo asks again.
  canMoveNodeTo(nodeId, targetId) {
    const allNodes = this.allNodes.get();
    if (!allNodes.has(nodeId) || !allNodes.has(targetId)) return false;
    const unitId = this.moveUnitId(nodeId);
    const kind = this.moveKind(unitId);
    if (!kind || kind !== this.moveKind(this.moveUnitId(targetId)))
      return false;
    for (let id = this.moveUnitId(targetId); id; id = allNodes.get(id)?.parentId ?? null) {
      if (id === unitId) return false;
    }
    return true;
  }
  moveNodeTo(nodeId, insertNodeId, location) {
    if (!this.canMoveNodeTo(nodeId, insertNodeId)) return;
    const unitId = this.moveUnitId(nodeId);
    const targetId = this.moveUnitId(insertNodeId);
    const node = this.allNodes.get().get(unitId);
    const targetNode = this.allNodes.get().get(targetId);
    const isPane = node.nodeType === "Pane";
    const offset = location === "before" ? 0 : 1;
    const oldParentId = node.parentId || "";
    const newParentId = targetNode.parentId || "";
    const oldIndex = this.getChildNodeIDs(oldParentId).indexOf(unitId);
    const newIndex = removeFromArray(this.getChildNodeIDs(newParentId), unitId).indexOf(
      targetId
    ) + offset;
    const touchedPaneIds = isPane ? [] : [this.paneOf(oldParentId), this.paneOf(newParentId)];
    let oldPaneIds = null;
    let newPaneIds = null;
    if (isPane) {
      const storyFragment = this.allNodes.get().get(oldParentId);
      if (storyFragment?.nodeType === "StoryFragment") {
        oldPaneIds = [...storyFragment.paneIds];
        newPaneIds = insertAt(
          oldPaneIds,
          unitId,
          removeFromArray(oldPaneIds, unitId).indexOf(targetId) + offset
        );
      }
    }
    const writePaneIds = (ctx, paneIds) => {
      const storyFragment = ctx.allNodes.get().get(oldParentId);
      if (!paneIds || !storyFragment) return;
      const updatedFragment = {
        ...storyFragment,
        paneIds: [...paneIds]
      };
      ctx.modifyNodes([updatedFragment], { recordHistory: false });
    };
    const apply = (ctx) => {
      placeNodeInContext(ctx, unitId, oldParentId, newParentId, newIndex);
      writePaneIds(ctx, newPaneIds);
      ctx.touchPanes(touchedPaneIds);
    };
    const revert = (ctx) => {
      placeNodeInContext(ctx, unitId, newParentId, oldParentId, oldIndex);
      writePaneIds(ctx, oldPaneIds);
      ctx.touchPanes(touchedPaneIds);
    };
    apply(this);
    if (!this.isTemplate.get()) {
      if (VERBOSE)
        console.log("[Nodes] Action: moveNodeTo", {
          nodeId,
          insertNodeId,
          location
        });
      this.history.addPatch({
        op: 2 /* REPLACE */,
        undo: revert,
        redo: apply
      });
    }
  }
  getPaneImageFileIds(paneId) {
    const paneNode = this.allNodes.get().get(paneId);
    if (!paneNode || paneNode.nodeType !== "Pane") return [];
    const pane = paneNode;
    let creativeFileIds = [];
    if (pane.htmlAst) {
      creativeFileIds = extractFileIdsFromAst(pane.htmlAst);
    }
    const allNodes = this.getNodesRecursively(paneNode);
    const embeddedFileIds = allNodes.filter(
      (node) => node.nodeType === "TagElement" && "tagName" in node && node.tagName === "img" && "fileId" in node && typeof node.fileId === "string"
    ).map((node) => node.fileId).filter((id) => id !== void 0);
    const bgFileIds = allNodes.filter(
      (node) => node.nodeType === "BgPane" && "type" in node && node.type === "background-image" && "fileId" in node && typeof node.fileId === "string"
    ).map((node) => node.fileId).filter((id) => id !== void 0);
    return Array.from(
      /* @__PURE__ */ new Set([...embeddedFileIds, ...bgFileIds, ...creativeFileIds])
    );
  }
  getPaneImagesMap() {
    const paneNodes = Array.from(this.allNodes.get().values()).filter(
      (node) => node.nodeType === "Pane"
    );
    const result = {};
    paneNodes.forEach((pane) => {
      const fileIds = this.getPaneImageFileIds(pane.id);
      if (fileIds.length > 0) {
        result[pane.id] = fileIds;
      }
    });
    return result;
  }
  // Puts a pane that is already stored (Re-use Pane), with everything below
  // it, next to a pane of the page. One undo step: undo takes it off the page
  // and out of the store again.
  insertStoredPane(storyfragmentId, paneNode, childNodes, referencePaneId, location) {
    const paneId = paneNode.id;
    const pageOf = (ctx) => ctx.allNodes.get().get(storyfragmentId);
    const writePaneIds = (ctx, paneIds2) => ctx.modifyNodes([{ ...pageOf(ctx), paneIds: paneIds2 }], {
      recordHistory: false
    });
    const paneIds = pageOf(this).paneIds;
    const reference = paneIds.indexOf(referencePaneId);
    const index = reference === -1 ? paneIds.length : location === "before" ? reference : reference + 1;
    const place = (ctx) => {
      ctx.linkChildToParent(paneId, storyfragmentId, index);
      writePaneIds(ctx, insertAt(pageOf(ctx).paneIds, paneId, index));
    };
    this.addNodes([{ ...paneNode, parentId: storyfragmentId }, ...childNodes]);
    place(this);
    if (this.isTemplate.get()) return;
    const added = this.snapshotPane(paneId);
    this.history.addPatch({
      op: 0 /* ADD */,
      undo: (ctx) => {
        ctx.deleteNodes(
          ctx.getNodesRecursively(ctx.allNodes.get().get(paneId)).reverse()
        );
        writePaneIds(ctx, removeFromArray(pageOf(ctx).paneIds, paneId));
      },
      redo: (ctx) => {
        ctx.restorePane(added);
        place(ctx);
      }
    });
  }
  isSlugValid(slug, currentNodeId) {
    if (!slug || slug.length < 3) {
      return { isValid: false, error: "Slug must be at least 3 characters" };
    }
    if (reservedSlugs.includes(slug)) {
      return {
        isValid: false,
        error: "This URL is reserved and cannot be used"
      };
    }
    const validSlugPattern = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
    if (!validSlugPattern.test(slug)) {
      return {
        isValid: false,
        error: "Slug can only contain lowercase letters, numbers, and hyphens"
      };
    }
    const nodes = Array.from(this.allNodes.get().values());
    const duplicateNode = nodes.find(
      (node) => (node.nodeType === "StoryFragment" || node.nodeType === "Pane") && "slug" in node && node.slug === slug && node.id !== currentNodeId
    );
    if (duplicateNode) {
      return {
        isValid: false,
        error: `This URL is already in use by ${duplicateNode.nodeType === "Pane" ? "pane" : "page"}: ${duplicateNode.title}`
      };
    }
    return { isValid: true };
  }
  generateValidSlug(title, currentNodeId) {
    const slug = title.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
    if (this.isSlugValid(slug, currentNodeId)) {
      return slug;
    }
    let counter = 1;
    let newSlug = slug;
    while (!this.isSlugValid(newSlug, currentNodeId)) {
      newSlug = `${slug}-${counter}`;
      counter++;
    }
    return newSlug;
  }
  isBunnyVideoNode(node) {
    if (node.nodeType === "TagElement" && "tagName" in node) {
      const flatNode = node;
      return flatNode.tagName === "code" && "codeHookParams" in flatNode && Array.isArray(flatNode.codeHookParams) && typeof flatNode.copy === "string" && flatNode.copy.includes("bunny(");
    }
    return false;
  }
  getBunnyVideoUrl(nodeId) {
    const node = this.allNodes.get().get(nodeId);
    if (!node) return null;
    if (node.nodeType === "TagElement" && "codeHookParams" in node) {
      const flatNode = node;
      if (Array.isArray(flatNode.codeHookParams) && flatNode.codeHookParams.length > 0) {
        return flatNode.codeHookParams[0];
      }
    }
    return null;
  }
  // Every inline Bunny video of the page, once per video id, with the
  // chapters set on its widget (the first widget's, when a video is repeated).
  getAllBunnyVideoInfo() {
    const results = [];
    const processedVideoIds = /* @__PURE__ */ new Set();
    const allNodes = Array.from(this.allNodes.get().values());
    const BUNNY_EMBED_BASE_URL = "https://player.mediadelivery.net/embed/";
    const codeNodes = allNodes.filter(
      (node) => node.nodeType === "TagElement" && "tagName" in node && node.tagName === "code" && "codeHookParams" in node && "copy" in node && typeof node.copy === "string" && node.copy.includes("bunny(")
    );
    for (const codeNode of codeNodes) {
      if (Array.isArray(codeNode.codeHookParams) && codeNode.codeHookParams.length > 0) {
        const videoId = String(codeNode.codeHookParams[0] || "");
        const title = String(codeNode.codeHookParams[1] || "Untitled Video");
        if (videoId && /^\d+\/[a-f0-9\-]{36}$/.test(videoId)) {
          if (!processedVideoIds.has(videoId)) {
            let chapters = [];
            try {
              const parsed = JSON.parse(
                String(codeNode.codeHookParams[2] || "[]")
              );
              if (Array.isArray(parsed)) {
                chapters = parsed.filter(
                  (chapter) => !!chapter && typeof chapter.title === "string" && typeof chapter.startTime === "number" && Number.isFinite(chapter.startTime) && chapter.startTime >= 0
                );
              }
            } catch {
              chapters = [];
            }
            results.push({
              url: `${BUNNY_EMBED_BASE_URL}${videoId}`,
              title,
              videoId,
              chapters
            });
            processedVideoIds.add(videoId);
          }
        }
      }
    }
    return results;
  }
  mapNodeHierarchy(nodes) {
    const nodeMap = {};
    nodes.forEach((node) => {
      nodeMap[node.id] = {
        id: node.id,
        nodeType: node.nodeType,
        tagName: node.tagName || "N/A",
        parentId: node.parentId,
        children: []
      };
    });
    nodes.forEach((node) => {
      if (node.parentId && nodeMap[node.parentId]) {
        nodeMap[node.parentId].children.push(nodeMap[node.id]);
      }
    });
    return nodes.filter((node) => !node.parentId || !nodeMap[node.parentId]).map((node) => nodeMap[node.id]);
  }
  /**
   * "Remove formatting": takes a formatting node away and leaves everything
   * it held (text, links, nested formatting) in its place, as one undo step.
   * @param nodeId - The ID of the formatting node to unwrap.
   */
  unwrapNode(nodeId) {
    const plan = unwrapPlan(
      this.allNodes.get(),
      this.parentNodes.get(),
      nodeId
    );
    if (!plan) {
      console.warn("unwrapNode: Node or parent not found.");
      return;
    }
    this.changePane(this.getClosestNodeTypeFromId(nodeId, "Pane"), () => {
      const allNodes = new Map(this.allNodes.get());
      const parentNodes = new Map(this.parentNodes.get());
      for (const id of plan.remove) {
        allNodes.delete(id);
        parentNodes.delete(id);
      }
      for (const node of plan.set) {
        allNodes.set(node.id, node);
      }
      parentNodes.set(plan.parentId, plan.children);
      this.allNodes.set(allNodes);
      this.parentNodes.set(parentNodes);
    });
  }
  /**
   * Restyles a pane from a design: the design's content (which already holds
   * the pane's copy) replaces everything below the pane, and its background
   * colour and shape replace the pane's. One undo step.
   */
  restylePane(paneId, template) {
    const pane = this.allNodes.get().get(paneId);
    if (!pane) return;
    const { markdown, gridLayout, bgPane } = cloneDeep(template);
    const newNodes = [];
    if (markdown) {
      newNodes.push({ ...markdown, parentId: paneId });
      newNodes.push(...markdown.nodes || []);
    }
    if (gridLayout) {
      newNodes.push({ ...gridLayout, parentId: paneId });
      for (const column of gridLayout.nodes || []) {
        newNodes.push({ ...column, parentId: gridLayout.id });
        newNodes.push(...column.nodes || []);
      }
    }
    if (bgPane) newNodes.push({ ...bgPane, parentId: paneId });
    this.changePane(paneId, () => {
      this.deleteChildren(paneId);
      this.addNodes(newNodes);
      this.modifyNodes(
        [
          {
            ...pane,
            bgColour: template.bgColour,
            isDecorative: template.isDecorative,
            heightOffsetDesktop: template.heightOffsetDesktop,
            heightOffsetMobile: template.heightOffsetMobile,
            heightOffsetTablet: template.heightOffsetTablet,
            heightRatioDesktop: template.heightRatioDesktop,
            heightRatioMobile: template.heightRatioMobile,
            heightRatioTablet: template.heightRatioTablet
          }
        ],
        { recordHistory: false }
      );
    });
  }
  // Gives a pane this background in place of any it has, as one undo step.
  replaceBackground(paneId, background) {
    this.changePane(paneId, () => {
      const allNodes = this.allNodes.get();
      this.deleteNodes(
        this.getChildNodeIDs(paneId).map((id) => allNodes.get(id)).filter((node) => node?.nodeType === "BgPane")
      );
      this.addNode(background);
    });
  }
  // Sets a Word Carousel's words and speed. The span's text is the first
  // word, exactly as typed. One undo step; nothing when nothing changed.
  setWordCarousel(nodeId, words, speed) {
    const span = this.allNodes.get().get(nodeId);
    if (!span) return;
    const wordCarouselPayload = { words, speed };
    const text = this.getChildNodeIDs(nodeId).map((id) => this.allNodes.get().get(id)?.copy || "").join("");
    const replaceText = words.length > 0 && text !== words[0];
    if (!replaceText && span.wordCarouselPayload && isDeepEqual(span.wordCarouselPayload, wordCarouselPayload))
      return;
    this.changePane(this.getClosestNodeTypeFromId(nodeId, "Pane"), () => {
      if (replaceText) {
        this.deleteChildren(nodeId);
        this.addNode({
          id: ulid(),
          nodeType: "TagElement",
          tagName: "text",
          parentId: nodeId,
          copy: words[0]
        });
      }
      this.modifyNodes([{ ...span, wordCarouselPayload }], {
        recordHistory: false
      });
    });
  }
  /**
   * A block's text as committed from the editor: its children are replaced by
   * the parsed nodes, in one undo step. A second commit on the same block
   * within two seconds joins that step (the patch's key).
   */
  replaceBlockChildren(nodeId, newNodes) {
    const block = this.allNodes.get().get(nodeId);
    if (!block) return;
    const paneId = this.getClosestNodeTypeFromId(nodeId, "Pane");
    const committed = block.isPlaceholder ? { ...block, isPlaceholder: false } : block;
    const install = (ctx, children, self2) => {
      ctx.deleteChildren(nodeId);
      ctx.addNodes(children);
      if (ctx.allNodes.get().get(nodeId) !== self2) {
        const allNodes = new Map(ctx.allNodes.get());
        allNodes.set(nodeId, self2);
        ctx.allNodes.set(allNodes);
      }
      ctx.touchPanes([paneId]);
    };
    const originalChildren = this.getNodesRecursively(block).reverse().slice(1);
    install(this, newNodes, committed);
    if (!this.isTemplate.get()) {
      this.history.addPatch(
        {
          op: 2 /* REPLACE */,
          undo: (ctx) => install(ctx, originalChildren, block),
          redo: (ctx) => install(ctx, newNodes, committed)
        },
        { key: `text:${nodeId}` }
      );
    }
  }
  // Removes the nodes through one new Map per store and a new array per
  // child list it touches: nothing that was live is changed in place.
  deleteNodes(nodesList) {
    const deletedNodes = [];
    const allNodes = new Map(this.allNodes.get());
    const parentNodes = new Map(this.parentNodes.get());
    const ownLists = /* @__PURE__ */ new Set();
    nodesList.forEach((node) => {
      if (!node) return;
      if (allNodes.delete(node.id)) {
        deletedNodes.push(node);
      }
      if (node.parentId !== null) {
        let children = parentNodes.get(node.parentId);
        if (children) {
          if (!ownLists.has(node.parentId)) {
            children = [...children];
            parentNodes.set(node.parentId, children);
            ownLists.add(node.parentId);
          }
          const index = children.indexOf(node.id);
          if (index !== -1) children.splice(index, 1);
        }
      }
    });
    this.allNodes.set(allNodes);
    this.parentNodes.set(parentNodes);
    return deletedNodes;
  }
  /**
   * Processes a TemplatePane's content (markdown, grid, or bgPane) and
   * returns a flat list of all nodes to be added to the store.
   * This is a de-duplicated helper used by addTemplatePane and fillContextPane.
   * @param paneTemplate - The TemplatePane object to process.
   * @param newPaneId - The ID of the parent Pane node.
   * @returns An array of BaseNode objects to be added to allNodes.
   */
  _processPaneTemplate(paneTemplate, newPaneId) {
    if (paneTemplate.htmlAst) {
      return [];
    }
    let allNodes = [];
    if (paneTemplate.markdown) {
      const duplicatedMarkdown = cloneDeep(
        paneTemplate.markdown
      );
      duplicatedMarkdown.id = paneTemplate.markdown.id || ulid();
      duplicatedMarkdown.markdownId = paneTemplate.markdown.markdownId || ulid();
      duplicatedMarkdown.parentId = newPaneId;
      let markdownNodes = [];
      if (duplicatedMarkdown.markdownBody) {
        const markdownGen = new MarkdownGenerator(this);
        markdownNodes = markdownGen.markdownToFlatNodes(
          duplicatedMarkdown.markdownBody,
          duplicatedMarkdown.id
        );
        allNodes = [...allNodes, duplicatedMarkdown, ...markdownNodes];
      } else if (typeof duplicatedMarkdown !== `undefined` && typeof duplicatedMarkdown.id === `string`) {
        const oldToNewIdMap = /* @__PURE__ */ new Map();
        const nodesClone = duplicatedMarkdown.nodes?.map((originalNode) => {
          const newNode = cloneDeep(originalNode);
          newNode.id = ulid();
          oldToNewIdMap.set(originalNode.id, newNode.id);
          return newNode;
        }) || [];
        nodesClone.forEach((node) => {
          if (node.parentId === paneTemplate.markdown?.id) {
            node.parentId = duplicatedMarkdown.id;
          } else {
            const newParentId = oldToNewIdMap.get(node.parentId || "");
            if (newParentId) {
              node.parentId = newParentId;
            }
          }
          markdownNodes.push(node);
        });
        allNodes = [...allNodes, duplicatedMarkdown, ...markdownNodes];
      }
    } else if (paneTemplate.gridLayout) {
      const duplicatedGrid = cloneDeep(
        paneTemplate.gridLayout
      );
      duplicatedGrid.id = paneTemplate.gridLayout.id || ulid();
      duplicatedGrid.parentId = newPaneId;
      allNodes.push(duplicatedGrid);
      const oldToNewIdMap = /* @__PURE__ */ new Map();
      const allOriginalNodes = [];
      const columnNodes = [];
      const markdownGen = new MarkdownGenerator(this);
      duplicatedGrid.nodes?.forEach((originalColumn) => {
        const newColumn = cloneDeep(originalColumn);
        newColumn.id = ulid();
        newColumn.markdownId = ulid();
        oldToNewIdMap.set(originalColumn.id, newColumn.id);
        columnNodes.push(newColumn);
        if (originalColumn.markdownBody) {
          const columnContentNodes = markdownGen.markdownToFlatNodes(
            originalColumn.markdownBody,
            newColumn.id
          );
          allNodes.push(...columnContentNodes);
        } else {
          originalColumn.nodes?.forEach((colNode) => {
            allOriginalNodes.push(colNode);
          });
        }
      });
      const allClonedDescendants = allOriginalNodes.map((originalNode) => {
        const newNode = cloneDeep(originalNode);
        newNode.id = ulid();
        oldToNewIdMap.set(originalNode.id, newNode.id);
        return newNode;
      });
      columnNodes.forEach((col) => {
        col.parentId = duplicatedGrid.id;
        allNodes.push(col);
      });
      allClonedDescendants.forEach((node) => {
        const newParentId = oldToNewIdMap.get(node.parentId || "");
        if (newParentId) {
          node.parentId = newParentId;
        }
        allNodes.push(node);
      });
    }
    if (paneTemplate.bgPane) {
      const bgPaneId = ulid();
      if (paneTemplate.bgPane.type === "visual-break") {
        const visualBreakPane = paneTemplate.bgPane;
        const bgPaneNode = {
          id: bgPaneId,
          nodeType: "BgPane",
          parentId: newPaneId,
          type: "visual-break",
          breakDesktop: visualBreakPane.breakDesktop,
          breakTablet: visualBreakPane.breakTablet,
          breakMobile: visualBreakPane.breakMobile
        };
        allNodes.push(bgPaneNode);
      } else if (paneTemplate.bgPane.type === "background-image") {
        const bgImagePane = paneTemplate.bgPane;
        const bgPaneNode = {
          ...bgImagePane,
          id: bgPaneId,
          nodeType: "BgPane",
          parentId: newPaneId
        };
        allNodes.push(bgPaneNode);
      } else if (paneTemplate.bgPane.type === "artpack-image") {
        const artpackBgPane = paneTemplate.bgPane;
        const bgPaneNode = {
          id: bgPaneId,
          nodeType: "BgPane",
          parentId: newPaneId,
          type: "artpack-image",
          collection: artpackBgPane.collection,
          image: artpackBgPane.image,
          src: artpackBgPane.src,
          srcSet: artpackBgPane.srcSet,
          alt: artpackBgPane.alt || `Artpack image`,
          objectFit: artpackBgPane.objectFit || "cover"
        };
        allNodes.push(bgPaneNode);
      }
    }
    return allNodes;
  }
};
var globalCtx = new NodesContext2();

// ../astro-tractstack/templates/src/utils/compositor/contrast.ts
init_define_import_meta_env();
function getContrastRatio(color1, color2) {
  const hexToRgb = (hex) => {
    const cleanHex = hex.replace("#", "");
    const r = parseInt(cleanHex.substring(0, 2), 16);
    const g = parseInt(cleanHex.substring(2, 4), 16);
    const b = parseInt(cleanHex.substring(4, 6), 16);
    return { r, g, b };
  };
  const getLuminance2 = (r, g, b) => {
    const [rs, gs, bs] = [r, g, b].map((c) => {
      c = c / 255;
      return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
    });
    return 0.2126 * rs + 0.7152 * gs + 0.0722 * bs;
  };
  const rgb1 = hexToRgb(color1);
  const rgb2 = hexToRgb(color2);
  const lum1 = getLuminance2(rgb1.r, rgb1.g, rgb1.b);
  const lum2 = getLuminance2(rgb2.r, rgb2.g, rgb2.b);
  const brightest = Math.max(lum1, lum2);
  const darkest = Math.min(lum1, lum2);
  return (brightest + 0.05) / (darkest + 0.05);
}

// ../astro-tractstack/templates/src/utils/compositor/TemplatePanes.ts
init_define_import_meta_env();
var getTemplateVisualBreakPane = (variant) => {
  const breakConfig = {
    collection: "kCz",
    image: variant,
    svgFill: "black"
  };
  return {
    nodeType: "Pane",
    title: "",
    slug: "",
    isDecorative: true,
    bgColour: "white",
    bgPane: {
      nodeType: "BgPane",
      type: "visual-break",
      breakDesktop: breakConfig,
      breakTablet: breakConfig,
      breakMobile: breakConfig
    }
  };
};

// ../astro-tractstack/templates/src/lib/storyData.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/utils/backend.ts
init_define_import_meta_env();

// ../astro-tractstack/templates/src/stores/backend.ts
init_define_import_meta_env();
var freshInstallStore = atom({});
var FRESH_INSTALL_CACHE_DURATION = 5 * 60 * 1e3;

// ../astro-tractstack/templates/src/lib/storyData.ts
function getStripeStyles(storyData) {
  const styles = {};
  const pair = parseStriping(storyData.striping);
  if (!pair) return styles;
  const info = storyData.stripePanes || {};
  const stripes = computeStriping(
    (storyData.paneIds || []).map((id) => ({ id, ...info[id] || {} })),
    pair
  );
  Object.entries(stripes).forEach(([id, stripe]) => {
    styles[id] = `background-color: ${stripe.background};` + (stripe.fill ? ` fill: ${stripe.fill};` : "");
  });
  return styles;
}
export {
  NodesContext2 as NodesContext,
  SvgBreaks,
  computeBreakColours,
  computeStriping,
  getContrastRatio,
  getStripeStyles,
  getTemplateVisualBreakPane,
  parseStriping
};
/*! Bundled license information:

react/cjs/react.production.js:
  (**
   * @license React
   * react.production.js
   *
   * Copyright (c) Meta Platforms, Inc. and affiliates.
   *
   * This source code is licensed under the MIT license found in the
   * LICENSE file in the root directory of this source tree.
   *)

react/cjs/react.development.js:
  (**
   * @license React
   * react.development.js
   *
   * Copyright (c) Meta Platforms, Inc. and affiliates.
   *
   * This source code is licensed under the MIT license found in the
   * LICENSE file in the root directory of this source tree.
   *)
*/
