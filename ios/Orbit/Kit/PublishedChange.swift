// SPDX-License-Identifier: GPL-3.0-or-later
import Combine

/// `@Published` that stays quiet when a value is set to what it already is. `@Published` announces every write, and each
/// one redraws every view that watches the object, in the middle of a scroll too.
@propertyWrapper
struct PublishedChange<Value: Equatable> {
    private var value: Value

    init(wrappedValue: Value) { value = wrappedValue }

    @available(*, unavailable, message: "Only in an ObservableObject")
    var wrappedValue: Value {
        get { fatalError() }
        set { fatalError() }
    }

    static subscript<Object: ObservableObject>(
        _enclosingInstance object: Object,
        wrapped _: ReferenceWritableKeyPath<Object, Value>,
        storage storage: ReferenceWritableKeyPath<Object, Self>
    ) -> Value where Object.ObjectWillChangePublisher == ObservableObjectPublisher {
        get { object[keyPath: storage].value }
        set {
            guard object[keyPath: storage].value != newValue else { return }
            object.objectWillChange.send()
            object[keyPath: storage].value = newValue
        }
    }
}
